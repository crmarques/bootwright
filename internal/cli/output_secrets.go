package cli

import (
	"io"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/custody"
	"github.com/crmarques/bootwright/internal/secrets/encryption"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

func validSecretContext(value secretstore.Context) bool {
	return value.Name != "" && value.Mode == "ready"
}

func validSecretPart(part secrets.Part) bool {
	switch part {
	case secrets.ValuePart, secrets.UsernamePart, secrets.PasswordPart, secrets.CertificatePart, secrets.PrivateKeyPart, secrets.PublicKeyPart:
		return true
	default:
		return false
	}
}

func validSecretParts(parts []secrets.Part) bool {
	seen := make(map[secrets.Part]bool, len(parts))
	for _, part := range parts {
		if !validSecretPart(part) || seen[part] {
			return false
		}
		seen[part] = true
	}
	return true
}

func validSecretIdentity(secretType, source string) bool {
	switch secretType {
	case "opaque", "token", "usernamePassword", "dockerConfigJson", "caBundle", "trustBundle", "tlsCertificate", "sshKeyPair":
	default:
		return false
	}
	switch source {
	case "contextStore", "generated":
		return true
	default:
		return false
	}
}

func validOptionalIdentifier(value *string) bool { return value == nil || *value != "" }

func validSecretCheck(result *custody.CheckResult) bool {
	if result == nil || !validSecretContext(result.Context) {
		return false
	}
	seen := make(map[string]bool, len(result.Secrets))
	for _, row := range result.Secrets {
		if row.Name == "" || seen[row.Name] || !validSecretIdentity(row.Type, row.Source) || len(row.Parts) == 0 || !validSecretParts(row.Parts) || !validOptionalIdentifier(row.Version) {
			return false
		}
		seen[row.Name] = true
		switch row.Status {
		case "available", "missing", "stale", "invalid":
		default:
			return false
		}
	}
	return true
}

func availableSecretCheck(result *custody.CheckResult) bool {
	if !validSecretCheck(result) {
		return false
	}
	for _, row := range result.Secrets {
		if row.Status != "available" {
			return false
		}
	}
	return true
}

func negativeSecretCheck(result *custody.CheckResult) bool {
	if !validSecretCheck(result) {
		return false
	}
	for _, row := range result.Secrets {
		if row.Status != "available" {
			return true
		}
	}
	return false
}

func validSecretList(result *custody.ListResult) bool {
	if result == nil || !validSecretContext(result.Context) {
		return false
	}
	seen := make(map[string]bool, len(result.Secrets))
	for _, row := range result.Secrets {
		if row.Name == "" || seen[row.Name] || !validSecretIdentity(row.Type, row.Source) || len(row.Parts) == 0 || !validSecretParts(row.Parts) || !validOptionalIdentifier(row.CurrentVersion) || row.BoundVersions < 0 {
			return false
		}
		seen[row.Name] = true
		switch row.State {
		case "current", "stale", "orphaned":
		default:
			return false
		}
	}
	return true
}

func validSecretMutation(verb secretVerb, result *custody.MutationResult) bool {
	if result == nil || !validSecretContext(result.Context) || result.Changed < 0 || result.Unchanged < 0 || !validSecretParts(result.Parts) {
		return false
	}
	switch verb {
	case secretGenerate:
		return len(result.Parts) == 0 && len(result.ChangedNames) == result.Changed && len(result.UnchangedNames) == result.Unchanged &&
			distinctNames(append(slices.Clone(result.ChangedNames), result.UnchangedNames...))
	case secretDelete:
		return result.Name != "" && len(result.Parts) == 0 && result.Changed+result.Unchanged == 1
	}
	return result.Name != ""
}

func distinctNames(names []string) bool {
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if name == "" || seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}

func validComponentRef(value secretstore.ComponentRef) bool {
	return value.ID != "" && value.InterfaceVersion > 0 && value.StateVersion > 0 && value.ConfigVersion > 0
}

func validComponentStatus(value encryption.ComponentStatus) bool {
	return value.ID != "" && value.InterfaceVersion > 0 && value.StateVersion > 0 && value.ConfigVersion > 0
}

func validSelection(value secretstore.Selection) bool {
	return api.ValidLexical(api.LexicalName, value.Type) && validComponentRef(value.Store) && validComponentRef(value.KeyCustody)
}

func validEncryptionMutation(result *encryption.MutationResult) bool {
	return result != nil && validSecretContext(result.Context) && validSelection(result.Implementation) && result.ActiveKey != "" &&
		result.ReencryptedVersions >= 0 && result.ReencryptedParts >= 0 && distinctNames(result.RetiredKeys)
}

func validEncryptionStatus(result *encryption.StatusResult) bool {
	if result == nil || result.Items.CurrentVersions < 0 || result.Items.BoundVersions < 0 || result.Items.MaterialParts < 0 || result.Items.RetainedArtifacts < 0 {
		return false
	}
	if result.Items.ReservedIdentities < 0 || result.Items.ReservedIdentities > result.Items.IdentityCap {
		return false
	}
	if result.Items.CleanupRequired && result.Context.Name == "" {
		return false
	}
	if !result.Initialized {
		return result.Implementation == nil && result.ActiveKey == nil && len(result.Keys) == 0 && result.Items == (encryption.ItemStatus{})
	}
	if result.Implementation == nil || result.Implementation.State == "" || result.ActiveKey == nil || *result.ActiveKey == "" {
		return false
	}
	if !api.ValidLexical(api.LexicalName, result.Implementation.Type) || !validComponentStatus(result.Implementation.Store) || !validComponentStatus(result.Implementation.KeyCustody) {
		return false
	}
	seen := make(map[string]bool, len(result.Keys))
	for _, key := range result.Keys {
		if key.ID == "" || key.State == "" || seen[key.ID] {
			return false
		}
		seen[key.ID] = true
	}
	return true
}

func writeSecretMutation(out io.Writer, verb secretVerb, result *custody.MutationResult) error {
	var text display
	switch verb {
	case secretGenerate:
		switch {
		case result.Changed > 0:
			text.headline("OK", "Secrets generated")
		case result.Unchanged > 0:
			text.headline("SKIPPED", "Generated Secrets are current")
		default:
			text.headline("SKIPPED", "No generated Secret is declared")
		}
		text.section("")
		text.fields(
			field{Label: "Changed", Value: displayNameList(result.ChangedNames)},
			field{Label: "Unchanged", Value: displayNameList(result.UnchangedNames)},
		)
	case secretDelete:
		if result.Changed > 0 {
			text.headline("OK", "Secret "+result.Name+" deleted")
		} else {
			text.headline("SKIPPED", "Secret "+result.Name+" has no current version; nothing was deleted")
		}
	default:
		text.headline("OK", "Secret set complete")
		text.section("")
		text.fields(
			field{Label: "Name", Value: result.Name},
			field{Label: "Changed", Value: strconv.Itoa(result.Changed)},
			field{Label: "Unchanged", Value: strconv.Itoa(result.Unchanged)},
			field{Label: "Parts", Value: displaySecretParts(result.Parts)},
		)
	}
	return text.writeTo(out)
}

func displayNameList(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	names = slices.Clone(names)
	slices.Sort(names)
	return strings.Join(names, ", ")
}

func writeSecretCheck(out, errOut io.Writer, command string, result *custody.CheckResult, diagnostics []diagnostic, exitCode int, jsonMode bool) error {
	presentation := displaySecretCheck(result)
	diagnostics = displayDiagnostics(diagnostics)
	if jsonMode {
		return writeEnvelope(out, newEnvelope(command, exitCode, presentation, diagnostics, []string{}))
	}
	if err := writeHumanDiagnostics(errOut, diagnostics); err != nil {
		return err
	}
	return writeSecretCheckText(out, result)
}

func writeSecretList(out io.Writer, command string, result *custody.ListResult, jsonMode bool) error {
	presentation := displaySecretList(result)
	if jsonMode {
		return writeEnvelope(out, newEnvelope(command, 0, presentation, []diagnostic{}, []string{}))
	}
	return writeSecretListText(out, result)
}

func writeSecretCheckText(out io.Writer, result *custody.CheckResult) error {
	var text display
	if len(result.Secrets) == 0 {
		text.headline("OK", "No declared secrets")
		return text.writeTo(out)
	}
	rows := make([][]string, 0, len(result.Secrets))
	for _, row := range sortedSecretCheckRows(result.Secrets) {
		rows = append(rows, []string{row.Name, row.Type, row.Source, displaySecretParts(row.Parts), row.Status, displayVersionOrdinal(row.Version, row.Sequence)})
	}
	text.resourceTable([]string{"NAME", "TYPE", "SOURCE", "PARTS", "STATUS", "VERSION"}, rows, tableStyle{Kind: "secret", Identity: 0, States: []int{4}})
	return text.writeTo(out)
}

func writeSecretListText(out io.Writer, result *custody.ListResult) error {
	var text display
	if len(result.Secrets) == 0 {
		text.headline("OK", "No stored secrets")
		return text.writeTo(out)
	}
	rows := make([][]string, 0, len(result.Secrets))
	for _, row := range sortedSecretListRows(result.Secrets) {
		rows = append(rows, []string{row.Name, row.Type, row.Source, displaySecretParts(row.Parts), row.State, displayVersionOrdinal(row.CurrentVersion, row.CurrentSequence), strconv.Itoa(row.BoundVersions)})
	}
	text.resourceTable([]string{"NAME", "TYPE", "SOURCE", "PARTS", "STATE", "CURRENT-VERSION", "BOUND-VERSIONS"}, rows, tableStyle{Kind: "secret", Identity: 0, States: []int{4}})
	return text.writeTo(out)
}

func revealedPart(result *custody.RevealResult, requested secrets.Part) ([]byte, bool) {
	if result == nil || result.Part != requested || !validSecretPart(requested) {
		return nil, false
	}
	value, present := result.Material.Part(requested)
	if !present || len(value) > secrets.MaxPartBytes || result.Material.Size() > secrets.MaxVersionBytes {
		clear(value)
		return nil, false
	}
	return value, true
}

func writeSecretReveal(out io.Writer, result *custody.RevealResult, requested secrets.Part) error {
	value, ok := revealedPart(result, requested)
	if !ok {
		return unsupportedResult()
	}
	defer clear(value)
	n, err := out.Write(value)
	if err == nil && n != len(value) {
		err = io.ErrShortWrite
	}
	return err
}

func writeEncryptionMutation(out io.Writer, rotation bool, result *encryption.MutationResult) error {
	action := "initialized"
	if rotation {
		action = "rotated"
	} else if !result.Changed {
		action = "already initialized"
	}
	var text display
	text.headline("OK", "Secret encryption "+action)
	text.section("")
	fields := []field{
		{Label: "Type", Value: result.Implementation.Type},
		{Label: "Store", Value: result.Implementation.Store.ID},
		{Label: "Key custody", Value: result.Implementation.KeyCustody.ID},
		{Label: "Active key", Value: result.ActiveKey},
	}
	if rotation {
		fields = append(fields,
			field{Label: "Retired keys", Value: displayNameList(result.RetiredKeys)},
			field{Label: "Re-encrypted", Value: strconv.Itoa(result.ReencryptedVersions) + " versions, " + strconv.Itoa(result.ReencryptedParts) + " parts"},
		)
	}
	text.fields(fields...)
	return text.writeTo(out)
}

func writeEncryptionStatus(out io.Writer, command string, result *encryption.StatusResult, jsonMode bool) error {
	if jsonMode {
		return writeEnvelope(out, newEnvelope(command, 0, displayEncryptionStatus(result), []diagnostic{}, []string{}))
	}
	var text display
	text.headline("", "Secret encryption")
	text.section("")
	status := []field{{Label: "Initialized", Value: strconv.FormatBool(result.Initialized)}}
	if result.Implementation == nil {
		status = append(status, field{Label: "Implementation", Value: "-"}, field{Label: "Active key", Value: "-"})
	} else {
		implementation := result.Implementation
		activeKey := "-"
		if result.ActiveKey != nil {
			activeKey = *result.ActiveKey
		}
		status = append(status,
			field{Label: "Implementation", Value: implementation.Type},
			field{Label: "State", Value: implementation.State, Tone: "state"},
			field{Label: "Store", Value: implementation.Store.ID},
			field{Label: "Key custody", Value: implementation.KeyCustody.ID},
			field{Label: "Active key", Value: activeKey},
		)
	}
	text.fields(status...)
	text.section("Keys")
	if len(result.Keys) == 0 {
		text.lines([]string{"none"})
	} else {
		rows := make([][]string, 0, len(result.Keys))
		for _, key := range sortedEncryptionKeys(result.Keys) {
			rows = append(rows, []string{key.ID, key.State, strconv.FormatUint(key.Seals, 10)})
		}
		text.resourceTable([]string{"KEY", "STATE", "SEALS"}, rows, tableStyle{Kind: "key", Identity: 0, States: []int{1}})
	}
	text.section("Items")
	text.fields(
		field{Label: "Current versions", Value: strconv.Itoa(result.Items.CurrentVersions)},
		field{Label: "Bound versions", Value: strconv.Itoa(result.Items.BoundVersions)},
		field{Label: "Material parts", Value: strconv.Itoa(result.Items.MaterialParts)},
		field{Label: "Reserved identities", Value: strconv.Itoa(result.Items.ReservedIdentities) + " of " + strconv.Itoa(result.Items.IdentityCap)},
		field{Label: "Retained artifacts", Value: strconv.Itoa(result.Items.RetainedArtifacts)},
		field{Label: "Cleanup required", Value: strconv.FormatBool(result.Items.CleanupRequired)},
	)
	if result.Items.CleanupRequired {
		text.section("")
		text.fields(field{Label: "Next", Value: secrets.Command(result.Context.Name, "encryption init"), Tone: "command"})
	}
	return text.writeTo(out)
}

// sortedEncryptionKeys orders keys by the identifier a reader is shown, so
// text lists them in the order JSON does.
func sortedEncryptionKeys(keys []secretstore.Key) []secretstore.Key {
	keys = slices.Clone(keys)
	slices.SortStableFunc(keys, func(a, b secretstore.Key) int {
		return strings.Compare(escapeDisplayLine(a.ID), escapeDisplayLine(b.ID))
	})
	return keys
}

type secretCheckResult struct {
	Context resultContext    `json:"context"`
	Secrets []secretCheckRow `json:"secrets"`
}

func (secretCheckResult) resultKind() string { return "SecretCheck" }

type secretCheckRow struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Source   string   `json:"source"`
	Parts    []string `json:"parts"`
	Status   string   `json:"status"`
	Version  *string  `json:"version"`
	Sequence int      `json:"sequence"`
}

type secretListResult struct {
	Context resultContext   `json:"context"`
	Secrets []secretListRow `json:"secrets"`
}

func (secretListResult) resultKind() string { return "SecretList" }

type secretListRow struct {
	Name            string   `json:"name"`
	Type            string   `json:"type"`
	Source          string   `json:"source"`
	Parts           []string `json:"parts"`
	State           string   `json:"state"`
	CurrentVersion  *string  `json:"currentVersion"`
	CurrentSequence int      `json:"currentSequence"`
	BoundVersions   int      `json:"boundVersions"`
}

func displaySecretCheck(result *custody.CheckResult) secretCheckResult {
	out := secretCheckResult{Context: displaySecretContext(result.Context), Secrets: make([]secretCheckRow, len(result.Secrets))}
	for i, row := range sortedSecretCheckRows(result.Secrets) {
		out.Secrets[i] = secretCheckRow{
			Name: escapeDisplayLine(row.Name), Type: escapeDisplayLine(row.Type), Source: escapeDisplayLine(row.Source),
			Parts: displaySecretPartValues(row.Parts), Status: escapeDisplayLine(row.Status),
			Version: displayOptionalIdentifierPointer(row.Version), Sequence: row.Sequence,
		}
	}
	return out
}

func displaySecretList(result *custody.ListResult) secretListResult {
	out := secretListResult{Context: displaySecretContext(result.Context), Secrets: make([]secretListRow, len(result.Secrets))}
	for i, row := range sortedSecretListRows(result.Secrets) {
		out.Secrets[i] = secretListRow{
			Name: escapeDisplayLine(row.Name), Type: escapeDisplayLine(row.Type), Source: escapeDisplayLine(row.Source),
			Parts: displaySecretPartValues(row.Parts), State: escapeDisplayLine(row.State),
			CurrentVersion: displayOptionalIdentifierPointer(row.CurrentVersion), CurrentSequence: row.CurrentSequence,
			BoundVersions: row.BoundVersions,
		}
	}
	return out
}

func sortedSecretCheckRows(rows []custody.CheckRow) []custody.CheckRow {
	rows = slices.Clone(rows)
	slices.SortStableFunc(rows, func(a, b custody.CheckRow) int { return strings.Compare(a.Name, b.Name) })
	return rows
}

func sortedSecretListRows(rows []custody.ListRow) []custody.ListRow {
	rows = slices.Clone(rows)
	slices.SortStableFunc(rows, func(a, b custody.ListRow) int { return strings.Compare(a.Name, b.Name) })
	return rows
}

func displaySecretContext(value secretstore.Context) resultContext {
	return resultContext{Name: escapeDisplayLine(value.Name), Mode: escapeDisplayLine(value.Mode)}
}

func displaySecretParts(parts []secrets.Part) string {
	if len(parts) == 0 {
		return "-"
	}
	values := make([]string, len(parts))
	for i, part := range parts {
		values[i] = string(part)
	}
	slices.Sort(values)
	return strings.Join(values, ",")
}

func displaySecretPartValues(parts []secrets.Part) []string {
	values := make([]string, len(parts))
	for i, part := range parts {
		values[i] = escapeDisplayLine(string(part))
	}
	slices.Sort(values)
	return values
}

// A version is shown to a person by its per-secret ordinal. The durable
// identifier stays in JSON, which is what any tool should reference.
func displayVersionOrdinal(value *string, sequence int) string {
	if value == nil || sequence <= 0 {
		return "-"
	}
	return "v" + strconv.Itoa(sequence)
}

func displayOptionalIdentifierPointer(value *string) *string {
	if value == nil {
		return nil
	}
	display := escapeDisplayLine(*value)
	return &display
}

type componentStatus struct {
	ID               string `json:"id"`
	InterfaceVersion int    `json:"interfaceVersion"`
	StateVersion     int    `json:"stateVersion"`
	ConfigVersion    int    `json:"configVersion"`
}

type implementationStatus struct {
	Type       string          `json:"type"`
	Store      componentStatus `json:"store"`
	KeyCustody componentStatus `json:"keyCustody"`
	State      string          `json:"state"`
}

type encryptionStatusResult struct {
	Initialized    bool                  `json:"initialized"`
	Implementation *implementationStatus `json:"implementation"`
	ActiveKey      *string               `json:"activeKey"`
	Keys           []encryptionKey       `json:"keys"`
	Items          encryptionItems       `json:"items"`
}

func (encryptionStatusResult) resultKind() string { return "EncryptionStatus" }

type encryptionKey struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Seals uint64 `json:"seals"`
}

type encryptionItems struct {
	CurrentVersions    int  `json:"currentVersions"`
	BoundVersions      int  `json:"boundVersions"`
	MaterialParts      int  `json:"materialParts"`
	ReservedIdentities int  `json:"reservedIdentities"`
	IdentityCap        int  `json:"identityCap"`
	RetainedArtifacts  int  `json:"retainedArtifacts"`
	CleanupRequired    bool `json:"cleanupRequired"`
}

func displayEncryptionStatus(result *encryption.StatusResult) *encryptionStatusResult {
	items := result.Items
	out := &encryptionStatusResult{
		Initialized: result.Initialized, ActiveKey: displayOptionalIdentifierPointer(result.ActiveKey), Keys: make([]encryptionKey, len(result.Keys)),
		Items: encryptionItems{
			CurrentVersions: items.CurrentVersions, BoundVersions: items.BoundVersions, MaterialParts: items.MaterialParts,
			ReservedIdentities: items.ReservedIdentities, IdentityCap: items.IdentityCap,
			RetainedArtifacts: items.RetainedArtifacts, CleanupRequired: items.CleanupRequired,
		},
	}
	if result.Implementation != nil {
		implementation := result.Implementation
		out.Implementation = &implementationStatus{Type: escapeDisplayLine(implementation.Type), Store: displayComponent(implementation.Store), KeyCustody: displayComponent(implementation.KeyCustody), State: escapeDisplayLine(implementation.State)}
	}
	for i, key := range sortedEncryptionKeys(result.Keys) {
		out.Keys[i] = encryptionKey{ID: escapeDisplayLine(key.ID), State: escapeDisplayLine(key.State), Seals: key.Seals}
	}
	return out
}

func displayComponent(value encryption.ComponentStatus) componentStatus {
	return componentStatus{ID: escapeDisplayLine(value.ID), InterfaceVersion: value.InterfaceVersion, StateVersion: value.StateVersion, ConfigVersion: value.ConfigVersion}
}

// Secret info exposes custody metadata through a CLI-owned tagged DTO. It
// never acquires material or invokes availability checks.
type secretInfoResult secretListResult

func (secretInfoResult) resultKind() string { return "SecretInfo" }

func writeSecretInfo(out io.Writer, command string, result *custody.ListResult, jsonMode bool) error {
	if jsonMode {
		return writeEnvelope(out, newEnvelope(command, 0, secretInfoResult(displaySecretList(result)), []diagnostic{}, []string{}))
	}
	var text display
	if len(result.Secrets) == 0 {
		text.headline("OK", "No stored secrets are selected")
		return text.writeTo(out)
	}
	full := presentationFor(out).Detail == "full"
	for index, row := range sortedSecretListRows(result.Secrets) {
		if index > 0 {
			text.separate()
		}
		text.resourceHeading("secret", row.Name, row.State)
		text.subsection("Identity")
		text.mutedFields(field{Label: "Type", Value: row.Type}, field{Label: "Parts", Value: displaySecretParts(row.Parts)})
		text.subsection("Custody")
		custody := []field{{Label: "Source", Value: row.Source},
			{Label: "Current version", Value: displayVersionOrdinal(row.CurrentVersion, row.CurrentSequence)},
			{Label: "Bound versions", Value: strconv.Itoa(row.BoundVersions)}}
		if full && row.CurrentVersion != nil {
			custody = append(custody, field{Label: "Version ID", Value: *row.CurrentVersion})
		}
		text.mutedFields(custody...)
	}
	return text.writeTo(out)
}
