package contexts

import "github.com/crmarques/bootwright/internal/diagnostics"

type DamageScope string

const (
	StoreDamage           DamageScope = "store"
	ContextDamage         DamageScope = "context"
	RevisionDamage        DamageScope = "revision"
	OperationRecordDamage DamageScope = "operation-record"
)

type Damage struct {
	Scope   DamageScope
	Subject string
	Entry   string
	Code    string
	Message string
	Exit    string
}

func (d Damage) Refusal() error {
	return diagnostics.NewFailureWithRemediation(d.Code, d.Message, "", d.Exit)
}
