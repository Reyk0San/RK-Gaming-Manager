package backup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// RecoveryDataOpts requires the future lifecycle coordinator to establish
// exclusive application quiescence before calling recovery. The backup lease
// excludes cooperating backup mutations, not arbitrary application writers.
// This primitive must not be wired to an HTTP handler without that coordinator.
type RecoveryDataOpts struct {
	RequireQuiesced func() error
	MaxMigration    string
	MinMigration    string
}

// RecoverRestoreData resolves a prepared attempt or resumes committed data
// recovery. It never executes restore SQL, reconnects services, clears the
// maintenance gate or marks the app Ready. Both resulting journal phases
// remain active until lifecycle recovery has been completed.
func (s *Service) RecoverRestoreData(ctx context.Context, opts RecoveryDataOpts) (RestoreRecoveryReport, error) {
	blocked := RestoreRecoveryReport{State: RecoveryBlocked}
	if err := ctx.Err(); err != nil {
		return blocked, err
	}
	if opts.RequireQuiesced == nil {
		return blocked, errors.New("recovery requires application quiescence")
	}
	release, err := s.acquireOperationLease()
	if err != nil {
		return blocked, err
	}
	defer release()
	return s.recoverRestoreDataLocked(ctx, opts)
}

// The startup coordinator keeps the same directory lease through data
// recovery, service validation and durable lifecycle completion.
func (s *Service) recoverRestoreDataLocked(ctx context.Context, opts RecoveryDataOpts) (RestoreRecoveryReport, error) {
	blocked := RestoreRecoveryReport{State: RecoveryBlocked}
	if err := ctx.Err(); err != nil {
		return blocked, err
	}
	if opts.RequireQuiesced == nil {
		return blocked, errors.New("recovery requires application quiescence")
	}
	if err := opts.RequireQuiesced(); err != nil {
		return blocked, fmt.Errorf("recovery quiescence: %w", err)
	}

	report, err := s.inspectRestoreRecoveryLocked(ctx)
	if err != nil {
		return report, err
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	switch report.State {
	case RecoveryInactive:
		return report, nil
	case RecoveryPrepared:
		if report.Journal.Phase == RestorePhasePrepared {
			if err := s.advanceRestoreJournal(report.Journal, RestorePhaseAborted); err != nil {
				return report, err
			}
		}
		return report, nil
	case RecoveryCommitted:
		j := report.Journal
		if opts.MaxMigration == "" {
			return report, errors.New("recovery requires the supported migration version")
		}
		if j.Phase == RestorePhaseApplying {
			if err := s.advanceRestoreJournal(j, RestorePhaseCommitted); err != nil {
				return report, err
			}
		}
		if err := s.recoverCommittedCovers(ctx, *j, opts); err != nil {
			return report, err
		}
		if j.Phase == RestorePhaseCommitted {
			if err := s.advanceRestoreJournal(j, RestorePhaseDataRecovered); err != nil {
				return report, err
			}
		}
		return report, nil
	default:
		return report, errors.New("restore outcome unresolved; recovery remains blocked")
	}
}

func (s *Service) recoverCommittedCovers(ctx context.Context, j RestoreJournal, opts RecoveryDataOpts) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "nexorious-recover-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	snapshot := filepath.Join(tmp, "source.tar.gz")
	digest, err := snapshotRestoreArchive(filepath.Join(s.backupPath, j.SourceFile), snapshot)
	if err != nil {
		return err
	}
	if digest != j.Proof.ArchiveSHA256 {
		return errors.New("recovery snapshot SHA-256 mismatch")
	}
	extraction := filepath.Join(tmp, "extracted")
	if err := os.Mkdir(extraction, 0o700); err != nil {
		return err
	}
	dir, manifest, err := prepareVerifiedArchive(snapshot, extraction, opts.MaxMigration, opts.MinMigration)
	if err != nil {
		return fmt.Errorf("validate recovery archive: %w", err)
	}
	if manifest.MigrationVersion != j.MigrationVersion {
		return errors.New("recovery migration identity mismatch")
	}
	return promoteRecoveryCovers(ctx, filepath.Join(dir, "cover_art"), s.storagePath, j.Proof.OperationID)
}

// Compare exact relative paths, types, and file content rather than relying
// on the historical concatenated directory checksum alone.
func recoveryCoverTree(ctx context.Context, root string) (map[string]string, bool, error) {
	result := make(map[string]string)
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return result, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !info.IsDir() {
		return nil, false, errors.New("cover tree root is not a directory")
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == root {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			result[rel] = "dir"
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("non-regular entry in cover tree")
		}
		digest, _, err := checksumFile(path)
		if err != nil {
			return err
		}
		result[rel] = "file:" + digest
		return nil
	})
	return result, true, err
}

func equalRecoveryTrees(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for name, value := range a {
		if b[name] != value {
			return false
		}
	}
	return true
}

func syncRecoveryPath(path string) error {
	f, err := os.Open(path) //nolint:gosec // G304: internal recovery tree or configured storage directory opened for durability sync
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return f.Sync()
}

func syncRecoveryTree(root string) error {
	var dirs []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, path)
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("non-regular entry in cover tree")
		}
		return syncRecoveryPath(path)
	})
	if err != nil {
		return err
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := syncRecoveryPath(dirs[i]); err != nil {
			return err
		}
	}
	return nil
}

// Promote a fully verified staging tree on the storage filesystem. The old
// tree is retained at a deterministic per-attempt name. The only intermediate
// missing-live-tree window is recoverable while the application is quiesced.
// If both the old tree and an unexpected current tree exist, fail closed.
func promoteRecoveryCovers(ctx context.Context, source, storage, operationID string) error {
	if storage == "" || !validProofHex(operationID, 16) {
		return errors.New("invalid cover recovery destination")
	}
	want, _, err := recoveryCoverTree(ctx, source)
	if err != nil {
		return err
	}
	destination := filepath.Join(storage, "cover_art")
	previous := filepath.Join(storage, ".rk-cover-recovery-"+operationID+"-previous")
	current, exists, err := recoveryCoverTree(ctx, destination)
	if err != nil {
		return err
	}
	previousInfo, err := os.Lstat(previous)
	hasPrevious := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if hasPrevious && !previousInfo.IsDir() {
		return errors.New("invalid prior cover tree")
	}
	if exists && equalRecoveryTrees(want, current) {
		if err := syncRecoveryTree(destination); err != nil {
			return err
		}
		return syncRecoveryPath(storage)
	}
	if exists && hasPrevious {
		return errors.New("unexpected live cover tree with prior recovery tree present")
	}

	stageParent, err := os.MkdirTemp(storage, ".rk-cover-stage-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stageParent) }()
	stage := filepath.Join(stageParent, "covers")
	if _, _, err := copyDir(source, stage); err != nil {
		return err
	}
	got, present, err := recoveryCoverTree(ctx, stage)
	if err != nil {
		return err
	}
	if !present || !equalRecoveryTrees(want, got) {
		return errors.New("staged cover tree verification failed")
	}
	if err := syncRecoveryTree(stage); err != nil {
		return err
	}
	if err := syncRecoveryPath(stageParent); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if exists {
		if err := os.Rename(destination, previous); err != nil {
			return err
		}
		if err := syncRecoveryPath(storage); err != nil {
			return err
		}
	}
	if err := os.Rename(stage, destination); err != nil {
		return err
	}
	if err := syncRecoveryPath(stageParent); err != nil {
		return err
	}
	if err := syncRecoveryPath(storage); err != nil {
		return err
	}
	final, present, err := recoveryCoverTree(ctx, destination)
	if err != nil {
		return err
	}
	if !present || !equalRecoveryTrees(want, final) {
		return errors.New("promoted cover tree verification failed")
	}
	return nil
}
