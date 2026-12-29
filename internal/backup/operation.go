package backup

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
)

// acquireOperation serializes directory mutations for this service and for
// other cooperating processes using the same backup directory. The lock file
// is permanent: unlinking it would allow a second process to lock a new inode.
func (s *Service) acquireOperation() (func(), error) {
	release, err := s.acquireOperationLease()
	if err != nil {
		return nil, err
	}
	journal, err := ReadRestoreJournal(s.backupPath)
	if err != nil || (journal != nil && !terminalRestorePhase(journal.Phase)) {
		release()
		return nil, fmt.Errorf("%w: unresolved or invalid restore journal", ErrOperationInProgress)
	}
	if err := s.cleanupArchiveStagesLocked(); err != nil {
		release()
		return nil, fmt.Errorf("clean interrupted backup staging: %w", err)
	}
	return release, nil
}

// acquireOperationLease is the raw serialization primitive. Only recovery
// inspection and recovery orchestration may bypass the unresolved-journal gate.
func (s *Service) acquireOperationLease() (func(), error) {
	if !s.mu.TryLock() {
		return nil, ErrOperationInProgress
	}
	releaseMutex := true
	defer func() {
		if releaseMutex {
			s.mu.Unlock()
		}
	}()

	releaseFile, err := acquireBackupDirectoryFileLease(s.backupPath, ".rk-backup-operation.lock")
	if err != nil {
		return nil, err
	}
	releaseMutex = false
	return func() {
		releaseFile()
		s.mu.Unlock()
	}, nil
}

// AcquireApplicationLifecycleLease excludes another cooperating serve or
// migration process for the entire application's lifetime. It is separate
// from the operation lease so HTTP and scheduled backups may still mutate
// archives while the single application instance is serving.
func (s *Service) AcquireApplicationLifecycleLease() (func(), error) {
	release, err := acquireBackupDirectoryFileLease(s.backupPath, ".rk-application-lifecycle.lock")
	if err != nil {
		return nil, err
	}
	return sync.OnceFunc(release), nil
}

// Permanent lock files must never be unlinked while a process may hold them.
func acquireBackupDirectoryFileLease(dir, name string) (func(), error) {
	if dir == "" {
		return nil, fmt.Errorf("backup directory is not configured")
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create backup directory: %w", err)
	}
	path := filepath.Join(dir, name)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // G304: fixed internal lock name in trusted backup directory; regular-file identity checked before locking
	if err != nil {
		return nil, fmt.Errorf("open backup operation lock: %w", err)
	}
	opened, statErr := file.Stat()
	current, pathErr := os.Lstat(path)
	if statErr != nil || pathErr != nil || !opened.Mode().IsRegular() ||
		!current.Mode().IsRegular() || !os.SameFile(opened, current) {
		_ = file.Close()
		return nil, fmt.Errorf("backup operation lock is not a stable regular file")
	}
	if err := lockOperationFile(file); err != nil {
		_ = file.Close()
		return nil, err
	}
	return func() {
		// Closing the sole handle releases the OS lock, including on process exit.
		if err := file.Close(); err != nil {
			slog.Error("close backup operation lock", "err", err)
		}
	}, nil
}
