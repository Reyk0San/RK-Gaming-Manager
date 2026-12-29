package backup

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

var errArchiveNameCollision = errors.New("backup archive name already exists")

func newBackupID() (string, error) {
	var suffix [16]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", fmt.Errorf("generate backup id: %w", err)
	}
	return "nexorious-backup-" + time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(suffix[:]), nil
}

// publishArchive writes privately on the destination filesystem, validates the
// complete archive, and publishes it without replacing any existing path.
// An error after Link is deliberately not treated as a name collision: the
// final archive may already exist, and must never be overwritten or retried.
func publishArchive(final string, write func(io.Writer) error, validate func(string) error) error {
	parent := filepath.Dir(final)
	dir, err := os.Open(parent) //nolint:gosec // G304: parent is the configured backup publication directory
	if err != nil {
		return fmt.Errorf("open archive directory: %w", err)
	}
	defer func() { _ = dir.Close() }()

	tmp, err := os.CreateTemp(parent, archiveStagePrefix+"*")
	if err != nil {
		return fmt.Errorf("create archive staging file: %w", err)
	}
	name := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(name)
	}()

	if err := write(tmp); err != nil {
		return fmt.Errorf("write archive staging file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("sync archive staging file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close archive staging file: %w", err)
	}
	if err := validate(name); err != nil {
		return fmt.Errorf("validate staged archive: %w", err)
	}
	if err := os.Link(name, final); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%w: %s", errArchiveNameCollision, filepath.Base(final))
		}
		return fmt.Errorf("publish archive without replacement: %w", err)
	}
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("archive %s published but directory sync failed; verify before retry: %w", filepath.Base(final), err)
	}
	if err := os.Remove(name); err != nil {
		return fmt.Errorf("archive %s published but staging cleanup failed: %w", filepath.Base(final), err)
	}
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("archive %s published but cleanup sync failed; verify before retry: %w", filepath.Base(final), err)
	}
	return nil
}

// publishUploadedArchive uses exactly the same publication path as generated
// archives. Validation is performed on the private copy, not on a mutable path
// subsequently reopened by the publisher.
func (s *Service) publishUploadedArchive(src, dest string, opts RestoreOpts) error {
	return publishArchive(dest, func(w io.Writer) error {
		f, err := os.Open(src) //nolint:gosec // G304: source is the server-created temporary upload; private copy validated before publication
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		const maxUpload = int64(2 << 30)
		n, err := io.Copy(w, io.LimitReader(f, maxUpload+1))
		if err != nil {
			return err
		}
		if n > maxUpload {
			return fmt.Errorf("uploaded archive exceeds 2 GiB")
		}
		return nil
	}, func(path string) error {
		_, err := s.ValidateArchive(path, true, opts.MaxMigration, opts.MinMigration)
		return err
	})
}
