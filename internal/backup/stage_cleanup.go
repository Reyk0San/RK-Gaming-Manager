package backup

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

const archiveStagePrefix = ".rk-backup-stage-"

// os.CreateTemp currently appends a canonical unsigned 32-bit decimal
// suffix. Reserve that exact private namespace; do not glob broad prefixes.
func isArchiveStageName(name string) bool {
	suffix, ok := strings.CutPrefix(name, archiveStagePrefix)
	if !ok {
		return false
	}
	n, err := strconv.ParseUint(suffix, 10, 32)
	return err == nil && strconv.FormatUint(n, 10) == suffix
}

// cleanupArchiveStagesLocked runs only with the backup directory operation
// lease held, after the journal is known inactive/terminal. All cooperating
// publishers hold the same lease. This directory must remain private to RK;
// the legacy filename alone cannot authenticate a deliberately forged file.
func (s *Service) cleanupArchiveStagesLocked() error {
	// Use a directory root for relative operations; never recurse or follow
	// a staging symlink. An uncooperative external writer is not covered by
	// the service lease.
	root, err := os.OpenRoot(s.backupPath)
	if err != nil {
		return fmt.Errorf("open staging directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	dir, err := root.Open(".")
	if err != nil {
		return fmt.Errorf("open staging directory handle: %w", err)
	}
	defer func() { _ = dir.Close() }()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return fmt.Errorf("list staging directory: %w", err)
	}
	removed := false
	for _, entry := range entries {
		name := entry.Name()
		if !isArchiveStageName(name) {
			continue
		}
		info, err := root.Lstat(name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect archive stage %q: %w", name, err)
		}
		// A foreign mode, owner, directory, symlink or special file is not
		// an eligible private archive stage. On unsupported platforms,
		// ownership cannot be proved and the file is deliberately retained.
		if info.Mode() != 0o600 || !archiveStageOwnedByProcess(info) {
			continue
		}
		current, err := root.Lstat(name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("recheck archive stage %q: %w", name, err)
		}
		if !os.SameFile(info, current) || current.Mode() != 0o600 || !archiveStageOwnedByProcess(current) {
			continue
		}
		// Remove only the staging name. A published hard link to this
		// inode, if any, remains untouched.
		if err := root.Remove(name); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove orphan archive stage %q: %w", name, err)
		}
		removed = true
	}
	if removed {
		if err := dir.Sync(); err != nil {
			return fmt.Errorf("sync cleaned staging directory: %w", err)
		}
	}
	return nil
}
