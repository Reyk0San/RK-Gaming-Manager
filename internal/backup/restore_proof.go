package backup

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/uptrace/bun"
)

// RestoreProof is the identity of a particular attempted restore. The archive
// digest binds that attempt to the exact validated input, not its filename.
// The caller must persist this identity before launching the SQL runner.
type RestoreProof struct {
	OperationID   string `json:"operation_id"`
	ArchiveSHA256 string `json:"archive_sha256"`
}

const restoreProofLockSQL = "SELECT pg_advisory_xact_lock(1380667986, 1);"

const restoreProofSchemaSQL = `
CREATE SCHEMA IF NOT EXISTS _rk_restore_control;
CREATE TABLE IF NOT EXISTS _rk_restore_control.restore_commits (
    operation_id text PRIMARY KEY,
    archive_sha256 text NOT NULL,
    committed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
`

func validProofHex(s string, size int) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == size && hex.EncodeToString(b) == s
}

func (p RestoreProof) validate() error {
	if !validProofHex(p.OperationID, 16) || !validProofHex(p.ArchiveSHA256, 32) {
		return errors.New("invalid restore proof identity or archive SHA-256")
	}
	return nil
}

// NewRestoreProof assigns an unpredictable identity to a validated archive.
func NewRestoreProof(archiveSHA256 string) (RestoreProof, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return RestoreProof{}, fmt.Errorf("generate restore operation identity: %w", err)
	}
	p := RestoreProof{OperationID: hex.EncodeToString(id[:]), ArchiveSHA256: archiveSHA256}
	if err := p.validate(); err != nil {
		return RestoreProof{}, err
	}
	return p, nil
}

// RunPsqlRestoreWithProof uses the same transaction runner as RunPsqlRestore.
// The control schema is never reset with public and is excluded from dumps.
// A duplicate operation ID is an error: a witness must not be overwritten.
// This primitive is for compatible plain pg_dump scripts, not arbitrary SQL
// with its own transaction/connection control.
func RunPsqlRestoreWithProof(conn DBConnParams, sqlFilePath string, proof RestoreProof) error {
	if err := proof.validate(); err != nil {
		return err
	}
	prefix := restoreProofLockSQL + restoreProofSchemaSQL + restoreResetPublicSQL
	// Both values are strictly validated lowercase hexadecimal, so they cannot
	// contain SQL syntax, whitespace or quoting characters.
	suffix := restoreAuthInvalidationSQL + fmt.Sprintf(
		"INSERT INTO _rk_restore_control.restore_commits (operation_id, archive_sha256) VALUES ('%s','%s');",
		proof.OperationID, proof.ArchiveSHA256,
	)
	return runPsqlScript(conn, sqlFilePath, prefix, suffix)
}

// ReadRestoreProof checks an already launched attempt after the caller has
// resolved the executor's lifecycle. The transaction advisory lock serializes
// the read with an in-flight cooperating SQL restore. Read Committed gives
// the query after lock acquisition a fresh PostgreSQL snapshot.
// false means only that this witness is absent; it is NOT sufficient on its
// own to decide that an ambiguous/crashed transaction rolled back.
func ReadRestoreProof(ctx context.Context, db *bun.DB, proof RestoreProof) (bool, error) {
	if err := proof.validate(); err != nil {
		return false, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, restoreProofLockSQL); err != nil {
		return false, fmt.Errorf("wait for restore transaction: %w", err)
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT to_regclass('_rk_restore_control.restore_commits') IS NOT NULL").Scan(&exists); err != nil {
		return false, err
	}
	if !exists {
		return false, tx.Commit()
	}
	var digest string
	err = tx.QueryRowContext(ctx, "SELECT archive_sha256 FROM _rk_restore_control.restore_commits WHERE operation_id = ?", proof.OperationID).Scan(&digest)
	if errors.Is(err, sql.ErrNoRows) {
		return false, tx.Commit()
	}
	if err != nil {
		return false, err
	}
	if digest != proof.ArchiveSHA256 {
		return false, errors.New("restore proof archive SHA-256 mismatch")
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
