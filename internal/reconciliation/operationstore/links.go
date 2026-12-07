package operationstore

import (
	"context"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

// checkLinks verifies the relationships that depend on the published index.
// Registration calls it before budgets, claims or record publication.
func (s *Store) checkLinks(ctx context.Context, operation Operation) error {
	published := operation.PreviousPublished
	if operation.Verb == reconciliation.Apply {
		if operation.Restores != "" {
			if operation.Restores != published {
				return defectError("a restoring apply must restore the previously published operation")
			}
		} else if operation.Predecessor == "" && published == "" {
			return nil
		} else if operation.Predecessor != "" && operation.Predecessor != published {
			return defectError("an additive apply must add to the previously published apply")
		}
	}
	if published == "" {
		return defectError("the operation's links require a previously published operation")
	}
	current, _, err := s.readOperation(ctx, published)
	if err != nil {
		return err
	}
	if operation.Verb == reconciliation.Apply {
		if operation.Restores != "" {
			if !RestoresApply(current, operation.Predecessor) {
				return defectError("a restoring apply must restore a completed staged destroy of its predecessor")
			}
		} else if operation.Predecessor != "" && current.Verb != reconciliation.Apply {
			return defectError("an additive apply must add to the previously published apply")
		}
		return nil
	}
	if current.Verb == reconciliation.Destroy {
		if operation.Replaces != current.ID || operation.Source != current.Source {
			return defectError("a replacement removal must replace the previously published removal of the same apply")
		}
	} else if operation.Replaces != "" || operation.Source != current.ID {
		return defectError("a fresh removal must take back the previously published apply")
	}
	return nil
}
