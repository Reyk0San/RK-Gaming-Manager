package backup

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"
)

const RestoreJournalFile = ".rk-restore-journal.json"

const (
	RestorePhasePrepared         = "prepared"
	RestorePhaseApplying         = "tx_applying"
	RestorePhaseCommitted        = "db_committed"
	RestorePhaseCompleted        = "completed"
	RestorePhaseAborted          = "prepared_aborted"
	RestorePhaseAbortedCompleted = "aborted_completed"
	RestorePhaseDataRecovered    = "data_recovered"
)

// RestoreJournal links a durable attempt to the inputs it must preserve.
// No database URL, credential, absolute path or client-provided state.
type RestoreJournal struct {
	Version          int          `json:"version"`
	Phase            string       `json:"phase"`
	Proof            RestoreProof `json:"proof"`
	SourceFile       string       `json:"source_file"`
	PreRestoreFile   string       `json:"pre_restore_file,omitempty"`
	PreRestoreSHA256 string       `json:"pre_restore_sha256,omitempty"`
	MigrationVersion string       `json:"migration_version"`
	Setup            bool         `json:"setup"`
}

// Both terminal states release retention and allow a new restore attempt.
// AbortedCompleted records that no restoration SQL was applied.
func terminalRestorePhase(phase string) bool {
	return phase == RestorePhaseCompleted || phase == RestorePhaseAbortedCompleted
}

func journalArchiveName(name string) bool {
	return name != "" && filepath.Base(name) == name &&
		!strings.ContainsAny(name, "/\\") && strings.HasSuffix(name, ".tar.gz")
}

func (j RestoreJournal) validate() error {
	if j.Version != 1 || j.Proof.validate() != nil || !journalArchiveName(j.SourceFile) {
		return errors.New("invalid restore journal identity")
	}
	switch j.Phase {
	case RestorePhasePrepared, RestorePhaseApplying, RestorePhaseCommitted, RestorePhaseCompleted,
		RestorePhaseAborted, RestorePhaseDataRecovered, RestorePhaseAbortedCompleted:
	default:
		return errors.New("invalid restore journal phase")
	}
	if j.Setup {
		if j.PreRestoreFile != "" || j.PreRestoreSHA256 != "" {
			return errors.New("setup journal contains unexpected pre_restore")
		}
	} else if !journalArchiveName(j.PreRestoreFile) || j.PreRestoreFile == j.SourceFile ||
		!validProofHex(j.PreRestoreSHA256, 32) {
		return errors.New("invalid journal pre_restore reference")
	}
	return nil
}

// ReadRestoreJournal returns nil only for a truly missing journal. A corrupt
// or inaccessible journal must never be treated as an inactive restoration.
func ReadRestoreJournal(dir string) (*RestoreJournal, error) {
	path := filepath.Join(dir, RestoreJournalFile)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	const limit = 64 << 10
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("invalid restore journal file")
	}
	file, err := os.Open(path) //nolint:gosec // G304: fixed journal filename in trusted backup directory; regular-file and size checks precede opening
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errors.New("restore journal exceeds size limit")
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	var j RestoreJournal
	if err := decoder.Decode(&j); err != nil {
		return nil, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, errors.New("unexpected data after restore journal")
	}
	if err := j.validate(); err != nil {
		return nil, err
	}
	return &j, nil
}

// writeRestoreJournal is called only under the directory operation lease.
// A completed journal may be replaced by a new prepared attempt; active
// attempts can only move forward with the same immutable identities.
func writeRestoreJournal(dir string, j RestoreJournal) error {
	if err := j.validate(); err != nil {
		return err
	}
	old, err := ReadRestoreJournal(dir)
	if err != nil {
		return err
	}
	if old == nil || terminalRestorePhase(old.Phase) {
		if j.Phase != RestorePhasePrepared || (old != nil && old.Proof.OperationID == j.Proof.OperationID) {
			return errors.New("invalid new restore journal")
		}
	} else {
		previous := *old
		previous.Phase = j.Phase
		if previous != j {
			return errors.New("restore journal identity changed")
		}
		validTransition := ((old.Phase == RestorePhasePrepared && j.Phase == RestorePhaseApplying) ||
			(old.Phase == RestorePhaseApplying && j.Phase == RestorePhaseCommitted) ||
			(old.Phase == RestorePhaseCommitted && j.Phase == RestorePhaseCompleted) ||
			(old.Phase == RestorePhasePrepared && j.Phase == RestorePhaseAborted) ||
			(old.Phase == RestorePhaseCommitted && j.Phase == RestorePhaseDataRecovered) ||
			(old.Phase == RestorePhaseAborted && j.Phase == RestorePhaseAbortedCompleted) ||
			(old.Phase == RestorePhaseDataRecovered && j.Phase == RestorePhaseCompleted))
		if !validTransition {
			return errors.New("invalid restore journal transition")
		}
	}
	f, err := os.CreateTemp(dir, ".rk-restore-journal-stage-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer func() { _ = f.Close(); _ = os.Remove(name) }()
	if err := json.NewEncoder(f).Encode(j); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, filepath.Join(dir, RestoreJournalFile)); err != nil {
		return err
	}
	d, err := os.Open(dir) //nolint:gosec // G304: trusted journal directory opened for durability sync
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return d.Sync()
}

func (s *Service) advanceRestoreJournal(j *RestoreJournal, phase string) error {
	next := *j
	next.Phase = phase
	if err := writeRestoreJournal(s.backupPath, next); err != nil {
		return err
	}
	*j = next
	return nil
}

// snapshotRestoreArchive binds the proof to precisely the bytes extracted,
// not to a potentially mutable source pathname. Both staging directories
// are private and separate so the extractor sees exactly one archive root.
func snapshotRestoreArchive(source, destination string) (string, error) {
	in, err := os.Open(source) //nolint:gosec // G304: restore source selected within trusted backup directory; snapshot bound to SHA-256 proof
	if err != nil {
		return "", err
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("restore source is not a regular file")
	}
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // G304: exclusive creation of snapshot in private restore staging directory
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(out, h), in)
	closeErr := out.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Verify through a dedicated, short-lived connection, not a consumer pool
// that may already be closed or invalid after schema restoration.
func (s *Service) verifyRestoreCommit(proof RestoreProof) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db := bun.NewDB(sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN(s.databaseURL))), pgdialect.New())
	defer func() { _ = db.Close() }()
	present, err := ReadRestoreProof(ctx, db, proof)
	if err != nil {
		return err
	}
	if !present {
		return errors.New("restore commit proof absent")
	}
	return nil
}

func (s *Service) journalSourceName(path string) (string, error) {
	parent, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	dir, err := filepath.Abs(s.backupPath)
	if err != nil {
		return "", err
	}
	name := filepath.Base(path)
	if parent != dir || !journalArchiveName(name) {
		return "", fmt.Errorf("restore source must be in the configured backup directory")
	}
	return name, nil
}
