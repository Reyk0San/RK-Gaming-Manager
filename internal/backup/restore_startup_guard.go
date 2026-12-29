package backup

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// ErrRestoreStartupBlocked means normal application startup or database
// maintenance must not proceed. Recovery is a separate, explicit path.
var ErrRestoreStartupBlocked = errors.New("normal startup blocked by restore recovery")

// AcquireStartupRestoreGuard inspects the durable restore journal before
// normal startup can mutate or expose the database. It holds the ordinary
// backup operation lease until the caller finishes initializing. An active
// journal is never interpreted as permission to replay SQL, even when the
// commit proof is absent. Completed journals need no retained archives.
//
// This is not a multi-replica application lock: deployments must continue
// to use a single application instance and the same persistent backup path.
func (s *Service) AcquireStartupRestoreGuard(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, startupRestoreBlocked(RestoreRecoveryReport{State: RecoveryBlocked}, err)
	}
	release, err := s.acquireOperationLease()
	if err != nil {
		return nil, startupRestoreBlocked(RestoreRecoveryReport{State: RecoveryBlocked}, err)
	}
	report, err := s.inspectRestoreRecoveryLocked(ctx)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil || report.State != RecoveryInactive {
		release()
		return nil, startupRestoreBlocked(report, err)
	}
	if err := s.cleanupArchiveStagesLocked(); err != nil {
		release()
		return nil, startupRestoreBlocked(report, err)
	}
	// The serve path explicitly releases before starting HTTP and River,
	// and also defers release to cover every earlier initialization failure.
	return sync.OnceFunc(release), nil
}

func startupRestoreBlocked(report RestoreRecoveryReport, cause error) error {
	phase := "unknown"
	if report.Journal != nil {
		phase = report.Journal.Phase
	}
	if cause != nil {
		return fmt.Errorf("%w: state=%s phase=%s: %w", ErrRestoreStartupBlocked, report.State, phase, cause)
	}
	return fmt.Errorf("%w: state=%s phase=%s; recovery required", ErrRestoreStartupBlocked, report.State, phase)
}
