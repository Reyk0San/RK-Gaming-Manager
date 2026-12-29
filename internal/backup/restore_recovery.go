package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"
)

type RestoreRecoveryState string

const (
	RecoveryInactive      RestoreRecoveryState = "inactive"
	RecoveryPrepared      RestoreRecoveryState = "prepared_unapplied"
	RecoveryCommitted     RestoreRecoveryState = "commit_confirmed"
	RecoveryIndeterminate RestoreRecoveryState = "indeterminate"
	RecoveryBlocked       RestoreRecoveryState = "blocked"
)

// RestoreRecoveryReport is diagnostic evidence, not permission to resume
// service or mutate storage. Even a confirmed commit needs media and service
// recovery. Inactive only means there is no unresolved journal.
type RestoreRecoveryReport struct {
	State   RestoreRecoveryState
	Journal *RestoreJournal
}

// InspectRestoreRecovery serializes against cooperating backup operations.
// It neither advances the journal nor runs restore SQL, changes covers,
// releases maintenance, nor reconnects consumer services. The lease may
// create the standard permanent lock file; no archive is changed.
func (s *Service) InspectRestoreRecovery(ctx context.Context) (RestoreRecoveryReport, error) {
	report := RestoreRecoveryReport{State: RecoveryBlocked}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	release, err := s.acquireOperationLease()
	if err != nil {
		return report, err
	}
	defer release()
	return s.inspectRestoreRecoveryLocked(ctx)
}

// Caller holds the directory operation lease for inspection and any action.
func (s *Service) inspectRestoreRecoveryLocked(ctx context.Context) (RestoreRecoveryReport, error) {
	report := RestoreRecoveryReport{State: RecoveryBlocked}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	j, err := ReadRestoreJournal(s.backupPath)
	if err != nil {
		return report, fmt.Errorf("read recovery journal: %w", err)
	}
	report.Journal = j
	if j == nil || terminalRestorePhase(j.Phase) {
		// Completed archives can legitimately have been removed by retention.
		report.State = RecoveryInactive
		return report, nil
	}

	if err := checkRecoveryArchive(ctx, s.backupPath, j.SourceFile, j.Proof.ArchiveSHA256); err != nil {
		return report, fmt.Errorf("recovery source: %w", err)
	}
	if !j.Setup {
		if err := checkRecoveryArchive(ctx, s.backupPath, j.PreRestoreFile, j.PreRestoreSHA256); err != nil {
			return report, fmt.Errorf("recovery pre_restore: %w", err)
		}
	}

	u, err := url.Parse(s.databaseURL)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") ||
		u.Hostname() == "" || u.User == nil || u.User.Username() == "" || len(u.Path) <= 1 {
		return report, errors.New("invalid recovery database configuration")
	}
	proofCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	db := bun.NewDB(sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN(s.databaseURL))), pgdialect.New())
	defer func() { _ = db.Close() }()
	present, err := ReadRestoreProof(proofCtx, db, j.Proof)
	if err != nil {
		return report, fmt.Errorf("read recovery commit proof: %w", err)
	}
	report.State, err = classifyRestoreRecovery(j.Phase, present)
	return report, err
}

func classifyRestoreRecovery(phase string, present bool) (RestoreRecoveryState, error) {
	switch phase {
	case RestorePhasePrepared, RestorePhaseAborted:
		if present {
			return RecoveryBlocked, errors.New("prepared journal contradicts existing commit proof")
		}
		// The journal transition to applying is required before SQL starts.
		return RecoveryPrepared, nil
	case RestorePhaseApplying:
		if present {
			return RecoveryCommitted, nil
		}
		// An orphan executor might not yet have acquired the advisory lock.
		// Proof absence is not evidence that the attempt has rolled back.
		return RecoveryIndeterminate, nil
	case RestorePhaseCommitted, RestorePhaseDataRecovered:
		if present {
			return RecoveryCommitted, nil
		}
		return RecoveryBlocked, errors.New("committed journal lacks matching commit proof")
	default:
		return RecoveryBlocked, errors.New("unexpected active recovery phase")
	}
}

// Under the operation lease, verify that each protected archive still has
// the precise bytes recorded before the database phase. Reject symlinks.
func checkRecoveryArchive(ctx context.Context, dir, name, want string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !journalArchiveName(name) || !validProofHex(want, 32) {
		return errors.New("invalid recovery archive reference")
	}
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("recovery archive is not a regular file")
	}
	got, size, err := checksumFile(path)
	if err != nil {
		return err
	}
	after, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(info, after) || info.Size() != size || after.Size() != size ||
		!info.ModTime().Equal(after.ModTime()) || got != want {
		return errors.New("recovery archive identity or SHA-256 mismatch")
	}
	return ctx.Err()
}
