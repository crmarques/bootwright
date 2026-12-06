package contexts

import "github.com/crmarques/bootwright/internal/diagnostics"

// DamageScope is what a damage stops: the whole store, one context, one
// revision of a context or one operation's records.
type DamageScope string

const (
	StoreDamage           DamageScope = "store"
	ContextDamage         DamageScope = "context"
	RevisionDamage        DamageScope = "revision"
	OperationRecordDamage DamageScope = "operation-record"
)

// Damage is state the store or the lifecycle cannot verify. Only a command
// that names its subject refuses with it; a command that names nothing shows
// it.
type Damage struct {
	Scope   DamageScope
	Subject string
	Entry   string
	Code    string
	Message string
	Exit    string
}

// Refusal is the diagnostic a command naming the damaged subject refuses with.
func (d Damage) Refusal() error {
	return diagnostics.NewFailureWithRemediation(d.Code, d.Message, "", d.Exit)
}
