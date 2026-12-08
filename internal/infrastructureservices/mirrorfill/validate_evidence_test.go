package mirrorfill

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	secretmaterial "github.com/crmarques/bootwright/internal/secrets/material"
)

type evidenceValidator interface {
	Apply(context.Context, lifecycle.Execution) (lifecycle.Result, error)
	Destroy(context.Context, lifecycle.Execution) (lifecycle.Result, error)
	Observe(context.Context, lifecycle.Execution) (lifecycle.Observation, error)
	ObserveRemoval(context.Context, lifecycle.Execution) (lifecycle.Observation, error)
	ValidateEvidence(reconciliation.Block, reconciliation.Verb, json.RawMessage) error
}

type writtenEvidence struct {
	verb     reconciliation.Verb
	evidence json.RawMessage
}

func marshalled(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func applyWritten(t *testing.T, capability evidenceValidator, execution lifecycle.Execution) []writtenEvidence {
	t.Helper()
	applied, err := capability.Apply(context.Background(), execution)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	observed, err := capability.Observe(context.Background(), execution)
	if err != nil || observed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("observation = %+v (%v)", observed, err)
	}
	return []writtenEvidence{{reconciliation.Apply, applied.Evidence}, {reconciliation.Apply, observed.Evidence}}
}

func removalWritten(t *testing.T, capability evidenceValidator, execution lifecycle.Execution) []writtenEvidence {
	t.Helper()
	destroyed, err := capability.Destroy(context.Background(), execution)
	if err != nil {
		t.Fatalf("destroy: %v", err)
	}
	removed, err := capability.ObserveRemoval(context.Background(), execution)
	if err != nil || removed.Effect != reconciliation.EffectCompleted {
		t.Fatalf("removal observation = %+v (%v)", removed, err)
	}
	return []writtenEvidence{{reconciliation.Destroy, destroyed.Evidence}, {reconciliation.Destroy, removed.Evidence}}
}

func TestTheFillsValidateTheirOwnEvidence(t *testing.T) {
	files, filesBlock := filesRequest(t)
	filesComplete := marshalled(t, FilesEvidence{Files: []FileEvidence{{Path: files.Files[0].Path, Verified: true}, {Path: files.Files[1].Path, Verified: true}},
		Postcondition: true, Request: filesBlock.RequestDigest, Version: FilesEvidenceVersion})
	filesRemoved := marshalled(t, FilesEvidence{Absent: true, Files: []FileEvidence{}, Postcondition: true, Request: filesBlock.RequestDigest, Version: FilesEvidenceVersion})
	filesGone := marshalled(t, FilesEvidence{Absent: true, Files: []FileEvidence{}, Request: filesBlock.RequestDigest, Version: FilesEvidenceVersion})
	filesExecution := lifecycle.Execution{Context: "lab", Block: filesBlock}
	filesWritten := append(
		applyWritten(t, NewFiles(&scriptedRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: filesComplete}}, clientArtifacts), filesExecution),
		removalWritten(t, NewFiles(&scriptedRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: filesRemoved}}, clientArtifacts), filesExecution)...)
	gone, err := NewFiles(&scriptedRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: filesGone}}, clientArtifacts).ObserveRemoval(context.Background(), filesExecution)
	if err != nil || gone.Effect != reconciliation.EffectCompleted {
		t.Fatalf("an unproved removal observation = %+v (%v)", gone, err)
	}
	filesWritten = append(filesWritten, writtenEvidence{reconciliation.Destroy, gone.Evidence})

	images, imagesBlock := imagesRequest(t)
	imagesComplete := marshalled(t, ImagesEvidence{Images: []ImageEvidence{
		{Repository: images.Images[0].Repository, Digest: images.Images[0].Digest, Verified: true},
		{Repository: images.Images[1].Repository, Digest: images.Images[1].Digest, Verified: true},
	}, Postcondition: true, Request: imagesBlock.RequestDigest, Version: ImagesEvidenceVersion})
	imagesWritten := append(
		applyWritten(t, NewImages(&scriptedRunner{result: lifecycle.RunResult{Outcome: "changed", Evidence: imagesComplete}}, pinnedImages), lifecycle.Execution{Context: "lab", Block: imagesBlock}),
		writtenEvidence{reconciliation.Destroy, nil})

	_, releaseBlock := releaseRequest(t, releaseDigest)
	releaseComplete := marshalled(t, ReleaseEvidence{Components: []ComponentEvidence{{Name: "cli", Digest: registryDigest}}, Digest: releaseDigest,
		Postcondition: true, Request: releaseBlock.RequestDigest, Signature: &SignatureEvidence{Digest: releaseDigest, Signer: "release"}, Version: ReleaseEvidenceVersion})
	releaseRunner := &lendingRunner{}
	releaseRunner.result = lifecycle.RunResult{Outcome: "changed", Evidence: releaseComplete}
	releaseWritten := append(
		applyWritten(t, NewReleases(releaseRunner, clusterReleases(releaseDigest), secretmaterial.RegistryAuth), lifecycle.Execution{Context: "lab", Block: releaseBlock, Material: releaseMaterial()}),
		writtenEvidence{reconciliation.Destroy, nil})

	for name, fill := range map[string]struct {
		capability evidenceValidator
		block      reconciliation.Block
		written    []writtenEvidence
		complete   []byte
		version    string
		removal    []byte
	}{
		"files":   {NewFiles(nil, clientArtifacts), filesBlock, filesWritten, filesComplete, FilesEvidenceVersion, filesRemoved},
		"images":  {NewImages(nil, pinnedImages), imagesBlock, imagesWritten, imagesComplete, ImagesEvidenceVersion, nil},
		"release": {NewReleases(nil, clusterReleases(releaseDigest), secretmaterial.RegistryAuth), releaseBlock, releaseWritten, releaseComplete, ReleaseEvidenceVersion, nil},
	} {
		t.Run(name, func(t *testing.T) {
			for index, written := range fill.written {
				if err := fill.capability.ValidateEvidence(fill.block, written.verb, written.evidence); err != nil {
					t.Fatalf("written evidence %d (%s) was refused: %v", index, written.verb, err)
				}
			}
			other := fill.block
			other.RequestDigest = strings.Repeat("e", 64)
			refused := map[string]writtenEvidence{
				"undecodable":       {reconciliation.Apply, json.RawMessage(`[`)},
				"an unknown member": {reconciliation.Apply, json.RawMessage(strings.Replace(string(fill.complete), "{", `{"extra":true,`, 1))},
				"another version":   {reconciliation.Apply, json.RawMessage(strings.Replace(string(fill.complete), fill.version, "mirror-evidence-v0", 1))},
				"no apply evidence": {reconciliation.Apply, nil},
			}
			if fill.removal != nil {
				refused["an apply form removed"] = writtenEvidence{reconciliation.Destroy, fill.complete}
				refused["a removal form applied"] = writtenEvidence{reconciliation.Apply, fill.removal}
				refused["no destroy evidence"] = writtenEvidence{reconciliation.Destroy, nil}
			}
			for name, evidence := range refused {
				if err := fill.capability.ValidateEvidence(fill.block, evidence.verb, evidence.evidence); err == nil {
					t.Errorf("%s was accepted", name)
				}
			}
			if err := fill.capability.ValidateEvidence(other, reconciliation.Apply, fill.complete); err == nil {
				t.Error("evidence naming another request was accepted")
			}
		})
	}
}

func TestTheTakenBackFillsRefuseApplyEvidenceUnderDestroy(t *testing.T) {
	images, imagesBlock := imagesRequest(t)
	imagesComplete := marshalled(t, ImagesEvidence{Images: []ImageEvidence{
		{Repository: images.Images[0].Repository, Digest: images.Images[0].Digest, Verified: true},
		{Repository: images.Images[1].Repository, Digest: images.Images[1].Digest, Verified: true},
	}, Postcondition: true, Request: imagesBlock.RequestDigest, Version: ImagesEvidenceVersion})
	_, releaseBlock := releaseRequest(t, releaseDigest)
	releaseComplete := marshalled(t, ReleaseEvidence{Components: []ComponentEvidence{{Name: "cli", Digest: registryDigest}}, Digest: releaseDigest,
		Postcondition: true, Request: releaseBlock.RequestDigest, Signature: &SignatureEvidence{Digest: releaseDigest, Signer: "release"}, Version: ReleaseEvidenceVersion})
	for name, fill := range map[string]struct {
		capability evidenceValidator
		block      reconciliation.Block
		complete   []byte
	}{
		"images":  {NewImages(nil, pinnedImages), imagesBlock, imagesComplete},
		"release": {NewReleases(nil, clusterReleases(releaseDigest), secretmaterial.RegistryAuth), releaseBlock, releaseComplete},
	} {
		if err := fill.capability.ValidateEvidence(fill.block, reconciliation.Apply, fill.complete); err != nil {
			t.Errorf("%s: the apply evidence was refused: %v", name, err)
		}
		if err := fill.capability.ValidateEvidence(fill.block, reconciliation.Destroy, fill.complete); err == nil {
			t.Errorf("%s: apply evidence validated as a taken-back removal", name)
		}
		if err := fill.capability.ValidateEvidence(fill.block, reconciliation.Destroy, nil); err != nil {
			t.Errorf("%s: the taken-back removal records nothing and was refused: %v", name, err)
		}
	}
}
