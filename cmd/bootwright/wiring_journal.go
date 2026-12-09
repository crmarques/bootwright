package main

import (
	"context"
	"errors"

	"github.com/crmarques/bootwright/internal/cli"
	"github.com/crmarques/bootwright/internal/confirm"
	environmentaccess "github.com/crmarques/bootwright/internal/environment/access"
	"github.com/crmarques/bootwright/internal/machine"
	machineaccess "github.com/crmarques/bootwright/internal/machine/access"
	"github.com/crmarques/bootwright/internal/machine/sessionpolicy"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/secrets/custody"
	"github.com/crmarques/bootwright/internal/secrets/encryption"
	"github.com/crmarques/bootwright/internal/trust/enrollment"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// commandJournal attributes each effectful command no lifecycle admission journals.
type commandJournal struct {
	lifecycle lifecycle.Service
	confirmer confirm.Confirmer
}

var errJournalSessionExit = errors.New("session returned a nonzero exit")

func (j commandJournal) mode(asks, skip bool) string {
	switch {
	case !asks:
		return "not-required"
	case skip || j.confirmer == nil || !j.confirmer.Interactive():
		return "unattended"
	}
	return "interactive"
}

func journaled[R any](ctx context.Context, j commandJournal, admission operationstore.JournalAdmission, run func(context.Context) (R, error)) (R, error) {
	var result R
	err := j.lifecycle.JournalCommand(ctx, admission, func(ctx context.Context) error {
		var err error
		result, err = run(ctx)
		if session, ok := any(result).(*machine.SessionResult); err == nil && ok && session != nil && session.ExitCode != 0 {
			return errJournalSessionExit
		}
		return err
	})
	if errors.Is(err, errJournalSessionExit) {
		err = nil
	}
	return result, err
}

func (j commandJournal) admission(verb string, asks, skip bool, scope operationstore.JournalScope) operationstore.JournalAdmission {
	return operationstore.JournalAdmission{Verb: verb, Confirmation: j.mode(asks, skip), Scope: scope}
}

type journaledContexts struct {
	cli.ContextService
	journal commandJournal
}

func (s journaledContexts) Update(ctx context.Context, request contexts.UpdateRequest) (*contexts.AdmissionResult, error) {
	if request.Check {
		return s.ContextService.Update(ctx, request)
	}
	return journaled(ctx, s.journal, s.journal.admission("context-update", true, request.SkipConfirmation, operationstore.JournalScope{}), func(ctx context.Context) (*contexts.AdmissionResult, error) {
		return s.ContextService.Update(ctx, request)
	})
}

type journaledSecrets struct {
	cli.SecretService
	journal commandJournal
}

func (s journaledSecrets) Set(ctx context.Context, request custody.SetRequest) (*custody.MutationResult, error) {
	return journaled(ctx, s.journal, s.journal.admission("secret-set", true, request.SkipConfirmation, operationstore.JournalScope{}), func(ctx context.Context) (*custody.MutationResult, error) {
		return s.SecretService.Set(ctx, request)
	})
}

func (s journaledSecrets) Generate(ctx context.Context, request custody.GenerateRequest) (*custody.MutationResult, error) {
	return journaled(ctx, s.journal, s.journal.admission("secret-generate", true, request.SkipConfirmation, operationstore.JournalScope{}), func(ctx context.Context) (*custody.MutationResult, error) {
		return s.SecretService.Generate(ctx, request)
	})
}

func (s journaledSecrets) Delete(ctx context.Context, request custody.DeleteRequest) (*custody.MutationResult, error) {
	return journaled(ctx, s.journal, s.journal.admission("secret-delete", true, request.SkipConfirmation, operationstore.JournalScope{}), func(ctx context.Context) (*custody.MutationResult, error) {
		return s.SecretService.Delete(ctx, request)
	})
}

type journaledEncryption struct {
	cli.EncryptionService
	journal commandJournal
}

func (s journaledEncryption) Init(ctx context.Context, request encryption.EncryptionInitRequest) (*encryption.MutationResult, error) {
	return journaled(ctx, s.journal, s.journal.admission("secret-encryption-init", false, false, operationstore.JournalScope{}), func(ctx context.Context) (*encryption.MutationResult, error) {
		return s.EncryptionService.Init(ctx, request)
	})
}

func (s journaledEncryption) Rotate(ctx context.Context, request encryption.EncryptionRotateRequest) (*encryption.MutationResult, error) {
	return journaled(ctx, s.journal, s.journal.admission("secret-encryption-rotate", true, request.SkipConfirmation, operationstore.JournalScope{}), func(ctx context.Context) (*encryption.MutationResult, error) {
		return s.EncryptionService.Rotate(ctx, request)
	})
}

type journaledTrust struct {
	cli.MachineTrustService
	journal commandJournal
}

func (s journaledTrust) Enroll(ctx context.Context, request enrollment.EnrollRequest) (*enrollment.Report, error) {
	if request.DryRun {
		return s.MachineTrustService.Enroll(ctx, request)
	}
	scope := operationstore.JournalScope{Machines: request.Machines}
	return journaled(ctx, s.journal, s.journal.admission("machine-trust", true, request.SkipConfirmation, scope), func(ctx context.Context) (*enrollment.Report, error) {
		return s.MachineTrustService.Enroll(ctx, request)
	})
}

type journaledSessions struct {
	machine cli.MachineAccessService
	copy    cli.MachineCopyService
	cluster cli.EnvironmentAccessService
	journal commandJournal
}

func (s journaledSessions) session(verb string, scope operationstore.JournalScope) operationstore.JournalAdmission {
	return s.journal.admission(verb, false, false, scope)
}

func (s journaledSessions) Rsh(ctx context.Context, request machineaccess.RshRequest) (*machine.SessionResult, error) {
	return journaled(ctx, s.journal, s.session("machine-rsh", operationstore.JournalScope{Machines: []string{request.Name}}), func(ctx context.Context) (*machine.SessionResult, error) {
		return s.machine.Rsh(ctx, request)
	})
}

func (s journaledSessions) Exec(ctx context.Context, request machineaccess.ExecRequest) (*machine.SessionResult, error) {
	return journaled(ctx, s.journal, s.session("machine-exec", operationstore.JournalScope{Machines: request.Names}), func(ctx context.Context) (*machine.SessionResult, error) {
		return s.machine.Exec(ctx, request)
	})
}

func (s journaledSessions) Copy(ctx context.Context, request machineaccess.CopyRequest) (*machineaccess.CopyResult, error) {
	return journaled(ctx, s.journal, s.session("machine-cp", operationstore.JournalScope{Machines: request.Names}), func(ctx context.Context) (*machineaccess.CopyResult, error) {
		return s.copy.Copy(ctx, request)
	})
}

func (s journaledSessions) ClusterRsh(ctx context.Context, request environmentaccess.ClusterRshRequest) (*machine.SessionResult, error) {
	return journaled(ctx, s.journal, s.session("cluster-rsh", operationstore.JournalScope{Clusters: []string{request.Name}}), func(ctx context.Context) (*machine.SessionResult, error) {
		return s.cluster.ClusterRsh(ctx, request)
	})
}

func (s journaledSessions) ClusterExec(ctx context.Context, request environmentaccess.ClusterExecRequest) (*machine.SessionResult, error) {
	return journaled(ctx, s.journal, s.session("cluster-exec", operationstore.JournalScope{Clusters: request.Names}), func(ctx context.Context) (*machine.SessionResult, error) {
		return s.cluster.ClusterExec(ctx, request)
	})
}

type journaledPolicy struct {
	cli.PolicyService
	journal commandJournal
}

func (s journaledPolicy) Set(ctx context.Context, contextName, file string, check bool) (string, []sessionpolicy.Grant, error) {
	if check {
		return s.PolicyService.Set(ctx, contextName, file, check)
	}
	var grants []sessionpolicy.Grant
	name, err := journaled(ctx, s.journal, s.journal.admission("policy-set", false, false, operationstore.JournalScope{}), func(ctx context.Context) (string, error) {
		name, set, err := s.PolicyService.Set(ctx, contextName, file, check)
		grants = set
		return name, err
	})
	return name, grants, err
}

func (s journaledPolicy) Delete(ctx context.Context, contextName string, confirmed bool) (string, bool, error) {
	var deleted bool
	name, err := journaled(ctx, s.journal, s.journal.admission("policy-delete", true, confirmed, operationstore.JournalScope{}), func(ctx context.Context) (string, error) {
		name, removed, err := s.PolicyService.Delete(ctx, contextName, confirmed)
		deleted = removed
		return name, err
	})
	return name, deleted, err
}

// journalCommands wraps every effectful command service no lifecycle admission journals.
func journalCommands(services *cli.Services, reconciler lifecycle.Service, confirmer confirm.Confirmer) {
	journal := commandJournal{lifecycle: reconciler, confirmer: confirmer}
	if services.Contexts != nil {
		services.Contexts = journaledContexts{services.Contexts, journal}
	}
	if services.Secrets != nil {
		services.Secrets = journaledSecrets{services.Secrets, journal}
	}
	if services.Encryption != nil {
		services.Encryption = journaledEncryption{services.Encryption, journal}
	}
	if services.Policy != nil {
		services.Policy = journaledPolicy{services.Policy, journal}
	}
	if services.MachineTrust != nil {
		services.MachineTrust = journaledTrust{services.MachineTrust, journal}
	}
	sessions := journaledSessions{machine: services.MachineAccess, copy: services.MachineCopy, cluster: services.EnvironmentAccess, journal: journal}
	if services.MachineAccess != nil {
		services.MachineAccess = sessions
	}
	if services.MachineCopy != nil {
		services.MachineCopy = sessions
	}
	if services.EnvironmentAccess != nil {
		services.EnvironmentAccess = sessions
	}
}
