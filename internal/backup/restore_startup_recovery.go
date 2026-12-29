package backup

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// StartupRecovery owns the backup operation lease from inspection through
// data recovery and the caller's readiness checks. It is for a single
// application's cold startup, not recovery alongside another live server.
type StartupRecovery struct {
	service *Service
	report  RestoreRecoveryReport
	release func()
	mu      sync.Mutex
	closed  bool
	done    bool
}

// BeginStartupRecovery never replays SQL. Only prepared/aborted attempts and
// matching committed proofs can reach the lifecycle completion step.
func (s *Service) BeginStartupRecovery(ctx context.Context, opts RecoveryDataOpts) (*StartupRecovery, error) {
	blocked := RestoreRecoveryReport{State: RecoveryBlocked}
	if err := ctx.Err(); err != nil {
		return nil, startupRestoreBlocked(blocked, err)
	}
	release, err := s.acquireOperationLease()
	if err != nil {
		return nil, startupRestoreBlocked(blocked, err)
	}
	report, err := s.recoverRestoreDataLocked(ctx, opts)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		release()
		return nil, startupRestoreBlocked(report, err)
	}
	// Preserve every artifact of a non-terminal recovery. Normal startup
	// and the first subsequent ordinary operation can safely remove stages.
	if report.State == RecoveryInactive {
		if err := s.cleanupArchiveStagesLocked(); err != nil {
			release()
			return nil, startupRestoreBlocked(report, err)
		}
	}
	return &StartupRecovery{service: s, report: report, release: release}, nil
}

// State is the recovery classification from BeginStartupRecovery. It is
// immutable, including after Complete, for use by the startup coordinator.
func (r *StartupRecovery) State() RestoreRecoveryState { return r.report.State }

// Complete is permitted only after the caller has validated the real
// application DB, migrations and (for a committed restore) credentials.
// Keep the lease through this callback and recheck the durable evidence.
// A failed check leaves the journal active for a subsequent cold startup.
func (r *StartupRecovery) Complete(ctx context.Context, verify func(context.Context, RestoreRecoveryState) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errors.New("startup recovery lease already released")
	}
	if r.done || r.report.State == RecoveryInactive {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return startupRestoreBlocked(r.report, err)
	}
	if verify == nil || r.report.Journal == nil {
		return startupRestoreBlocked(r.report, errors.New("recovery readiness verification required"))
	}
	current, err := r.service.inspectRestoreRecoveryLocked(ctx)
	if err != nil {
		return startupRestoreBlocked(current, err)
	}
	if current.State != r.report.State || current.Journal == nil || *current.Journal != *r.report.Journal {
		return startupRestoreBlocked(current, errors.New("recovery journal changed before completion"))
	}

	var terminal string
	switch {
	case current.State == RecoveryPrepared && current.Journal.Phase == RestorePhaseAborted:
		terminal = RestorePhaseAbortedCompleted
	case current.State == RecoveryCommitted && current.Journal.Phase == RestorePhaseDataRecovered:
		terminal = RestorePhaseCompleted
	default:
		return startupRestoreBlocked(current, errors.New("recovery data phase not complete"))
	}
	if err := verify(ctx, current.State); err != nil {
		return startupRestoreBlocked(current, fmt.Errorf("recovery readiness: %w", err))
	}
	if err := ctx.Err(); err != nil {
		return startupRestoreBlocked(current, err)
	}
	if err := r.service.advanceRestoreJournal(current.Journal, terminal); err != nil {
		return startupRestoreBlocked(current, fmt.Errorf("persist recovery completion: %w", err))
	}
	r.done = true
	return nil
}

// Close releases the lease but never advances the journal. A process exit
// before Complete leaves the durable intermediate phase available for retry.
func (r *StartupRecovery) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.closed = true
		r.release()
	}
}
