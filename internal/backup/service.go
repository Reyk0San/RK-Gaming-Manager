package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/uptrace/bun"

	"github.com/drzero42/nexorious/internal/logging"
)

// ErrOperationInProgress is returned when a backup or restore operation is already running.
var ErrOperationInProgress = errors.New("a backup or restore operation is already in progress")

// ErrRestoreDrain means the HTTP admission gate could not be drained before restore.
var ErrRestoreDrain = errors.New("restore request drain failed")

// ErrNotFound is returned when a requested backup archive does not exist.
var ErrNotFound = errors.New("backup not found")

// ErrInvalidBackupID is returned when a backup ID is empty or could escape the
// backup directory via path traversal.
var ErrInvalidBackupID = errors.New("invalid backup id")

// IncompatibleBackupError indicates a backup cannot be restored by this binary
// because of a version/compatibility mismatch — too old to adopt (predates
// v0.17.1), created by a newer Nexorious, or an unknown archive format. Its
// message is user-facing: restore handlers surface it verbatim with a 400 rather
// than a generic "restore failed", because the operator can act on it (upgrade
// the source, use a different backup, or export/import). Distinct from genuine
// corruption/internal errors, which stay opaque 500s.
type IncompatibleBackupError struct{ Msg string }

func (e *IncompatibleBackupError) Error() string { return e.Msg }

// Service handles backup create/list/delete/validate/restore operations.
type Service struct {
	db          *bun.DB
	databaseURL string
	backupPath  string
	storagePath string
	appVersion  string
	mu          sync.Mutex
}

// NewService creates a new backup service.
func NewService(db *bun.DB, databaseURL, backupPath, storagePath, appVersion string) *Service {
	return &Service{
		db:          db,
		databaseURL: databaseURL,
		backupPath:  backupPath,
		storagePath: storagePath,
		appVersion:  appVersion,
	}
}

// SetDB updates the database connection (used after restore reconnect).
func (s *Service) SetDB(db *bun.DB) {
	s.db = db
}

// CreateBackup creates a backup archive and returns the backup ID.
// backupType is "manual", "scheduled", or "pre_restore".
func (s *Service) CreateBackup(backupType string) (string, error) {
	release, err := s.acquireOperation()
	if err != nil {
		return "", err
	}
	defer release()
	return s.createBackupLocked(backupType)
}

// createBackupLocked is called only while the caller owns the operation lease.
func (s *Service) createBackupLocked(backupType string) (string, error) {
	conn, err := ParseDatabaseURL(s.databaseURL)
	if err != nil {
		return "", fmt.Errorf("create backup: %w", err)
	}

	id, err := newBackupID()
	if err != nil {
		return "", err
	}

	tmpDir, err := os.MkdirTemp("", "nexorious-backup-*")
	if err != nil {
		return "", fmt.Errorf("create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	backupDir := filepath.Join(tmpDir, id)
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		return "", fmt.Errorf("create backup dir: %w", err)
	}

	dbSQLPath := filepath.Join(backupDir, "database.sql")
	if err := RunPgDump(conn, dbSQLPath); err != nil {
		return "", fmt.Errorf("pg_dump: %w", err)
	}

	coverArtSrc := filepath.Join(s.storagePath, "cover_art")
	coverArtDst := filepath.Join(backupDir, "cover_art")
	coverArtCount, coverArtSize, err := copyDir(coverArtSrc, coverArtDst)
	if err != nil {
		return "", fmt.Errorf("copy cover art: %w", err)
	}

	ctx := context.Background()
	var statsUsers, statsGames, statsTags int
	_ = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&statsUsers)                     //nolint:errcheck // cosmetic stat; zero value acceptable on error
	_ = s.db.QueryRowContext(ctx, "SELECT COUNT(DISTINCT game_id) FROM user_games").Scan(&statsGames) //nolint:errcheck // cosmetic stat; zero value acceptable on error
	_ = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM tags").Scan(&statsTags)                       //nolint:errcheck // cosmetic stat; zero value acceptable on error

	var migrationVersion string
	_ = s.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(name), '') FROM bun_migrations").Scan(&migrationVersion) //nolint:errcheck // cosmetic stat; zero value acceptable on error

	dbChecksum, dbSize, err := checksumFile(dbSQLPath)
	if err != nil {
		return "", fmt.Errorf("hash database dump: %w", err)
	}
	coverArtChecksum, _, _, err := checksumDir(coverArtDst)
	if err != nil {
		return "", fmt.Errorf("hash cover art: %w", err)
	}

	manifest := Manifest{
		Version:           ManifestVersion,
		CreatedAt:         time.Now().UTC(),
		AppVersion:        s.appVersion,
		MigrationVersion:  migrationVersion,
		BackupType:        backupType,
		DatabaseFile:      "database.sql",
		DatabaseSizeBytes: dbSize,
		DatabaseChecksum:  "sha256:" + dbChecksum,
		CoverArtCount:     coverArtCount,
		CoverArtSizeBytes: coverArtSize,
		CoverArtChecksum:  "sha256:" + coverArtChecksum,
		StatsUsers:        statsUsers,
		StatsGames:        statsGames,
		StatsTags:         statsTags,
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(backupDir, "manifest.json"), manifestBytes, 0o600); err != nil {
		return "", fmt.Errorf("write manifest: %w", err)
	}

	if err := os.MkdirAll(s.backupPath, 0o750); err != nil {
		return "", fmt.Errorf("create backup path: %w", err)
	}
	var archivePath string
	for attempt := 0; ; attempt++ {
		archivePath = filepath.Join(s.backupPath, id+".tar.gz")
		err := createTarGz(archivePath, tmpDir, id)
		if err == nil {
			break
		}
		if !errors.Is(err, errArchiveNameCollision) || attempt == 3 {
			return "", fmt.Errorf("create archive: %w", err)
		}
		nextID, err := newBackupID()
		if err != nil {
			return "", err
		}
		if err := os.Rename(filepath.Join(tmpDir, id), filepath.Join(tmpDir, nextID)); err != nil {
			return "", fmt.Errorf("rename private backup staging directory: %w", err)
		}
		id = nextID
	}

	slog.InfoContext(ctx, "backup created", "id", id, "type", backupType, "path", archivePath)
	return id, nil
}

// ListBackups returns all backups sorted by created_at descending.
func (s *Service) ListBackups() ([]BackupInfo, error) {
	pattern := filepath.Join(s.backupPath, "nexorious-backup-*.tar.gz")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil, fmt.Errorf("glob backups: %w", err)
	}

	var backups []BackupInfo
	for _, archivePath := range matches {
		manifest, err := readManifestFromArchive(archivePath)
		if err != nil {
			slog.Warn("skipping invalid backup archive", "path", archivePath, logging.KeyErr, err)
			continue
		}
		var sizeBytes int64
		if info, statErr := os.Stat(archivePath); statErr == nil {
			sizeBytes = info.Size()
		}
		bi := BackupInfo{
			ID:         strings.TrimSuffix(filepath.Base(archivePath), ".tar.gz"),
			CreatedAt:  manifest.CreatedAt,
			BackupType: manifest.BackupType,
			SizeBytes:  sizeBytes,
		}
		bi.Stats.Users = manifest.StatsUsers
		bi.Stats.Games = manifest.StatsGames
		bi.Stats.Tags = manifest.StatsTags
		backups = append(backups, bi)
	}

	sort.Slice(backups, func(i, j int) bool {
		return backups[i].CreatedAt.After(backups[j].CreatedAt)
	})

	return backups, nil
}

// validateBackupID rejects backup IDs that could escape the backup directory
// via path traversal. A valid ID is a single path component with no separators,
// "..", NUL bytes, or surrounding whitespace.
func validateBackupID(backupID string) error {
	if backupID == "" {
		return fmt.Errorf("%w: empty", ErrInvalidBackupID)
	}
	if strings.ContainsAny(backupID, `/\`) || strings.Contains(backupID, "..") ||
		strings.ContainsRune(backupID, 0) || strings.TrimSpace(backupID) != backupID ||
		filepath.Base(backupID) != backupID {
		return fmt.Errorf("%w: %q", ErrInvalidBackupID, backupID)
	}
	return nil
}

// GetBackupPath returns the full filesystem path for a backup archive after
// validating backupID against path traversal.
func (s *Service) GetBackupPath(backupID string) (string, error) {
	if err := validateBackupID(backupID); err != nil {
		return "", err
	}
	return filepath.Join(s.backupPath, backupID+".tar.gz"), nil
}

// DeleteBackup removes a backup archive file.
func (s *Service) DeleteBackup(backupID string) error {
	if err := validateBackupID(backupID); err != nil {
		return err
	}
	release, err := s.acquireOperation()
	if err != nil {
		return err
	}
	defer release()
	return s.deleteBackupLocked(backupID)
}

func (s *Service) deleteBackupLocked(backupID string) error {
	path, err := s.GetBackupPath(backupID)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("delete backup %s: %w", backupID, ErrNotFound)
		}
		return fmt.Errorf("delete backup %s: %w", backupID, err)
	}
	slog.Info("backup deleted", "id", backupID)
	return nil
}

// ValidateArchive opens an archive, reads the manifest, checks database.sql exists,
// and optionally verifies SHA-256 checksums.
func (s *Service) ValidateArchive(archivePath string, verifyChecksums bool, maxMigrationVersion, minMigrationVersion string) (*Manifest, error) {
	if verifyChecksums {
		tmpDir, err := os.MkdirTemp("", "nexorious-verify-*")
		if err != nil {
			return nil, err
		}
		defer func() { _ = os.RemoveAll(tmpDir) }()
		_, manifest, err := prepareVerifiedArchive(archivePath, tmpDir, maxMigrationVersion, minMigrationVersion)
		return manifest, err
	}
	manifest, err := readManifestFromArchive(archivePath)
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	if err := validateManifestCompatibility(manifest, maxMigrationVersion, minMigrationVersion); err != nil {
		return nil, err
	}
	found, err := archiveContainsFile(archivePath, "database.sql")
	if err != nil {
		return nil, fmt.Errorf("check archive contents: %w", err)
	}
	if !found {
		return nil, fmt.Errorf("archive does not contain database.sql")
	}
	return manifest, nil
}

func validateManifestCompatibility(manifest *Manifest, maxMigrationVersion, minMigrationVersion string) error {
	if manifest.Version < 1 || manifest.Version > MaxManifestVersion {
		return &IncompatibleBackupError{Msg: fmt.Sprintf("unknown manifest version %d (max supported: %d)", manifest.Version, MaxManifestVersion)}
	}

	if maxMigrationVersion != "" && manifest.MigrationVersion > maxMigrationVersion {
		return &IncompatibleBackupError{Msg: fmt.Sprintf(
			"backup was created by a newer version of Nexorious (migration %s); this binary only supports up to migration %s — upgrade before restoring",
			manifest.MigrationVersion, maxMigrationVersion,
		)}
	}

	// Migration floor: a backup older than the v0.17.1 stepping stone cannot be
	// adopted by this binary. Restoring it would replace the database with an
	// un-adoptable schema and strand the instance in the refuse state, so reject
	// it here — before any database mutation. The source must first be upgraded
	// to v0.17.1 (or use export/import).
	if minMigrationVersion != "" && manifest.MigrationVersion < minMigrationVersion {
		return &IncompatibleBackupError{Msg: fmt.Sprintf(
			"backup predates v0.17.1 (migration %s); restore requires a backup at migration %s or later — upgrade the source instance to v0.17.1 first, or use export/import",
			manifest.MigrationVersion, minMigrationVersion,
		)}
	}

	return nil
}

// ArchiveInfo summarizes one candidate backup archive found in the backup
// directory. Files that fail to validate end-to-end (corrupt manifest,
// migration version newer than this binary supports, etc.) are still returned
// with Restorable=false and a human-readable Reason so the UI can show them.
type ArchiveInfo struct {
	Filename   string    `json:"filename"` // base name only
	SizeBytes  int64     `json:"size_bytes"`
	ModTime    time.Time `json:"mtime"`
	Manifest   *Manifest `json:"manifest,omitempty"`
	Restorable bool      `json:"restorable"`
	Reason     string    `json:"reason,omitempty"`
}

// BackupPath returns the configured backup directory path. Exposed so handlers
// can safely resolve a user-supplied filename to a full path under it.
func (s *Service) BackupPath() string {
	return s.backupPath
}

// ListAvailableArchives scans the configured backup directory (top-level only)
// for *.tar.gz files and returns metadata for each. Files appear regardless of
// whether they validate so callers can show non-restorable files with an
// explanation. Sorted newest mtime first.
//
// Returns an empty slice (not an error) when the directory is empty,
// unreadable, or doesn't exist — listing is best-effort discovery.
func (s *Service) ListAvailableArchives(ctx context.Context, maxMigrationVersion, minMigrationVersion string) ([]ArchiveInfo, error) {
	if s.backupPath == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(s.backupPath)
	if err != nil {
		// Missing dir / permission error is not fatal — listing is best-effort.
		slog.DebugContext(ctx, "ListAvailableArchives: ReadDir failed", "path", s.backupPath, logging.KeyErr, err)
		return nil, nil
	}

	infos := make([]ArchiveInfo, 0, len(entries))
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if !strings.HasSuffix(name, ".tar.gz") {
			continue
		}
		fullPath := filepath.Join(s.backupPath, name)
		fi, err := os.Lstat(fullPath)
		if err != nil {
			continue
		}
		// Only regular files. Skip symlinks, sockets, devices.
		if !fi.Mode().IsRegular() {
			continue
		}

		info := ArchiveInfo{
			Filename:  name,
			SizeBytes: fi.Size(),
			ModTime:   fi.ModTime().UTC(),
		}

		manifest, mErr := readManifestFromArchive(fullPath)
		switch {
		case mErr != nil:
			info.Restorable = false
			info.Reason = "unreadable manifest"
		case manifest.Version < 1 || manifest.Version > MaxManifestVersion:
			info.Restorable = false
			info.Reason = fmt.Sprintf("unknown manifest version %d (max supported: %d)", manifest.Version, MaxManifestVersion)
			info.Manifest = manifest
		case maxMigrationVersion != "" && manifest.MigrationVersion > maxMigrationVersion:
			info.Restorable = false
			info.Reason = fmt.Sprintf(
				"backup was created by a newer version of Nexorious (migration %s); this binary only supports up to migration %s — upgrade before restoring",
				manifest.MigrationVersion, maxMigrationVersion,
			)
			info.Manifest = manifest
		case minMigrationVersion != "" && manifest.MigrationVersion < minMigrationVersion:
			info.Restorable = false
			info.Reason = fmt.Sprintf(
				"backup predates v0.17.1 (migration %s); upgrade the source instance to v0.17.1 before restoring, or use export/import",
				manifest.MigrationVersion,
			)
			info.Manifest = manifest
		default:
			// Preliminary compatibility check only. Full archive integrity is
			// verified before restoring; discovery avoids decompressing all files.
			found, fErr := archiveContainsFile(fullPath, "database.sql")
			if fErr != nil || !found {
				info.Restorable = false
				info.Reason = "archive is missing database.sql"
			} else {
				info.Restorable = true
			}
			info.Manifest = manifest
		}

		infos = append(infos, info)
	}

	sort.Slice(infos, func(i, j int) bool {
		return infos[i].ModTime.After(infos[j].ModTime)
	})
	return infos, nil
}

// archiveContainsFile returns true if the .tar.gz archive contains an entry
// whose base name matches filename.
func archiveContainsFile(archivePath, filename string) (bool, error) {
	f, err := os.Open(archivePath) //nolint:gosec // archivePath is an internally-derived backup path, not user input
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return false, err
	}
	defer func() { _ = gr.Close() }()
	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if filepath.Base(hdr.Name) == filename {
			return true, nil
		}
	}
}

// ApplyRetention deletes backups exceeding the retention policy.
func (s *Service) ApplyRetention(retentionMode string, retentionValue int) error {
	release, err := s.acquireOperation()
	if err != nil {
		return err
	}
	defer release()
	return s.applyRetentionLocked(retentionMode, retentionValue)
}

func (s *Service) applyRetentionLocked(retentionMode string, retentionValue int) error {
	backups, err := s.ListBackups()
	if err != nil {
		return err
	}

	now := time.Now()

	for _, b := range backups {
		if b.BackupType == "pre_restore" && now.Sub(b.CreatedAt) > 7*24*time.Hour {
			if err := s.deleteBackupLocked(b.ID); err != nil {
				slog.Warn("retention: failed to delete old pre-restore backup", "id", b.ID, logging.KeyErr, err)
			}
		}
	}

	backups, err = s.ListBackups()
	if err != nil {
		return err
	}

	switch retentionMode {
	case "days":
		cutoff := now.AddDate(0, 0, -retentionValue)
		for _, b := range backups {
			if b.BackupType != "pre_restore" && b.CreatedAt.Before(cutoff) {
				if err := s.deleteBackupLocked(b.ID); err != nil {
					slog.Warn("retention: failed to delete old backup", "id", b.ID, logging.KeyErr, err)
				}
			}
		}
	case "count":
		nonPreRestore := 0
		for _, b := range backups {
			if b.BackupType == "pre_restore" {
				continue
			}
			nonPreRestore++
			if nonPreRestore > retentionValue {
				if err := s.deleteBackupLocked(b.ID); err != nil {
					slog.Warn("retention: failed to delete excess backup", "id", b.ID, logging.KeyErr, err)
				}
			}
		}
	}

	return nil
}

// --- Helper functions ---

func checksumFile(path string) (string, int64, error) {
	f, err := os.Open(path) //nolint:gosec // G304: checksum input derived from internal backup or recovery paths
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), size, nil
}

// Preserve the historical digest: concatenate file contents in WalkDir order.
func checksumDir(dir string) (string, int, int64, error) {
	h := sha256.New()
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return hex.EncodeToString(h.Sum(nil)), 0, 0, nil
	} else if err != nil {
		return "", 0, 0, err
	}
	var count int
	var size int64
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		f, err := os.Open(path) //nolint:gosec // G304: checksum input derived from internal backup or recovery paths
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		n, err := io.Copy(h, f)
		if err != nil {
			return err
		}
		count++
		size += n
		return nil
	})
	return hex.EncodeToString(h.Sum(nil)), count, size, err
}

func copyDir(src, dst string) (fileCount int, totalSize int64, err error) {
	if err := os.MkdirAll(dst, 0o750); err != nil {
		return 0, 0, err
	}
	if _, err := os.Stat(src); os.IsNotExist(err) {
		return 0, 0, nil
	}
	err = filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relPath, _ := filepath.Rel(src, path) //nolint:errcheck // path is always under src; cannot fail here
		dstPath := filepath.Join(dst, relPath)
		if d.IsDir() {
			return os.MkdirAll(dstPath, 0o750)
		}
		data, err := os.ReadFile(path) //nolint:gosec // path comes from WalkDir over an internal source dir, not user input
		if err != nil {
			return err
		}
		fileCount++
		totalSize += int64(len(data))
		return os.WriteFile(dstPath, data, 0o600) //nolint:gosec // dstPath is filepath.Join(dst, relPath) from WalkDir over an internal dir, not user input
	})
	return fileCount, totalSize, err
}

// writeTarFile writes the regular file at srcPath into tw under the given
// archive name (tarName).
func writeTarFile(tw *tar.Writer, srcPath, tarName string) error {
	info, err := os.Stat(srcPath)
	if err != nil {
		return err
	}
	header, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return err
	}
	header.Name = tarName
	if err := tw.WriteHeader(header); err != nil {
		return err
	}
	file, err := os.Open(srcPath) //nolint:gosec // srcPath is an internally-derived staged backup file, not user input
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	_, err = io.Copy(tw, file)
	return err
}

func createTarGz(archivePath, baseDir, dirName string) error {
	return publishArchive(archivePath, func(w io.Writer) error {
		return writeTarGz(w, baseDir, dirName)
	}, func(path string) error {
		_, err := (&Service{}).ValidateArchive(path, true, "", "")
		return err
	})
}

func writeTarGz(w io.Writer, baseDir, dirName string) error {
	gw := gzip.NewWriter(w)
	tw := tar.NewWriter(gw)

	srcDir := filepath.Join(baseDir, dirName)

	// Write manifest.json first so it is the leading entry in the (non-seekable)
	// gzip stream. readManifestFromArchive stops at the first manifest.json, so
	// listing a backup then decompresses only the tiny manifest instead of
	// advancing past the entire database.sql + cover art. See #983.
	manifestPath := filepath.Join(srcDir, "manifest.json")
	if err := writeTarFile(tw, manifestPath, filepath.Join(dirName, "manifest.json")); err != nil {
		return err
	}

	if err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == manifestPath {
			return nil // already written first; don't duplicate it
		}
		relPath, _ := filepath.Rel(baseDir, path) //nolint:errcheck // path is always under baseDir; cannot fail here
		info, err := d.Info()
		if err != nil {
			return err
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = relPath
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		file, err := os.Open(path) //nolint:gosec // path comes from WalkDir over an internal source dir, not user input
		if err != nil {
			return err
		}
		defer func() { _ = file.Close() }()
		_, err = io.Copy(tw, file)
		return err
	}); err != nil {
		return err
	}

	if err := tw.Close(); err != nil {
		return err
	}
	return gw.Close()
}

func readManifestFromArchive(archivePath string) (*Manifest, error) {
	f, err := os.Open(archivePath) //nolint:gosec // archivePath is from an internal backup-dir listing or validated by GetBackupPath, not user input
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer func() { _ = gr.Close() }()
	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("manifest.json not found in archive")
		}
		if err != nil {
			return nil, err
		}
		if filepath.Base(hdr.Name) == "manifest.json" {
			var m Manifest
			if err := json.NewDecoder(tr).Decode(&m); err != nil {
				return nil, fmt.Errorf("decode manifest: %w", err)
			}
			return &m, nil
		}
	}
}

// prepareVerifiedArchive extracts exactly once into a private directory. The
// caller restores those same verified files, never a reopened source archive.
func prepareVerifiedArchive(archivePath, tmpDir, maxMigration, minMigration string) (string, *Manifest, error) {
	if err := ExtractTarGz(archivePath, tmpDir); err != nil {
		return "", nil, fmt.Errorf("extract for verification: %w", err)
	}
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		return "", nil, err
	}
	if len(entries) != 1 || !entries[0].IsDir() {
		return "", nil, fmt.Errorf("archive must contain one backup directory")
	}
	dir := filepath.Join(tmpDir, entries[0].Name())
	manifestFile, err := os.Open(filepath.Join(dir, "manifest.json")) //nolint:gosec // G304: fixed manifest filename inside privately extracted and path-validated archive
	if err != nil {
		return "", nil, fmt.Errorf("open extracted manifest: %w", err)
	}
	defer func() { _ = manifestFile.Close() }()
	const maxManifestBytes = 1 << 20
	data, err := io.ReadAll(io.LimitReader(manifestFile, maxManifestBytes+1))
	if err != nil {
		return "", nil, fmt.Errorf("read extracted manifest: %w", err)
	}
	if len(data) > maxManifestBytes {
		return "", nil, fmt.Errorf("manifest exceeds maximum size")
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return "", nil, fmt.Errorf("decode extracted manifest: %w", err)
	}
	if err := validateManifestCompatibility(&manifest, maxMigration, minMigration); err != nil {
		return "", nil, err
	}
	if manifest.DatabaseFile != "database.sql" {
		return "", nil, fmt.Errorf("unsupported database filename %q", manifest.DatabaseFile)
	}
	dbChecksum, dbSize, err := checksumFile(filepath.Join(dir, "database.sql"))
	if err != nil {
		return "", nil, fmt.Errorf("hash extracted database: %w", err)
	}
	if dbSize <= 0 || dbSize != manifest.DatabaseSizeBytes {
		return "", nil, fmt.Errorf("database.sql size mismatch: got %d, expected %d", dbSize, manifest.DatabaseSizeBytes)
	}
	if dbChecksum != strings.TrimPrefix(manifest.DatabaseChecksum, "sha256:") {
		return "", nil, fmt.Errorf("database.sql checksum mismatch")
	}
	coverPath := filepath.Join(dir, "cover_art")
	if info, err := os.Stat(coverPath); err == nil && !info.IsDir() {
		return "", nil, fmt.Errorf("cover_art is not a directory")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", nil, err
	}
	coverChecksum, coverCount, coverSize, err := checksumDir(coverPath)
	if err != nil {
		return "", nil, fmt.Errorf("hash extracted cover art: %w", err)
	}
	if coverChecksum != strings.TrimPrefix(manifest.CoverArtChecksum, "sha256:") {
		return "", nil, fmt.Errorf("cover_art checksum mismatch")
	}
	if coverCount != manifest.CoverArtCount || coverSize != manifest.CoverArtSizeBytes {
		return "", nil, fmt.Errorf("cover_art count or size mismatch")
	}
	return dir, &manifest, nil
}

// maxDecompressedBytes caps the total uncompressed size ExtractTarGz will write,
// guarding against decompression-bomb archives whose small compressed form
// expands to exhaust disk. It is a var so tests can lower it.
var maxDecompressedBytes int64 = 20 << 30 // 20 GiB

// ExtractTarGz extracts a .tar.gz archive to destDir. It rejects entries whose
// path would escape destDir and aborts if the total decompressed size exceeds
// maxDecompressedBytes.
func ExtractTarGz(archivePath, destDir string) error {
	f, err := os.Open(archivePath) //nolint:gosec // archivePath is validated against traversal by GetBackupPath / the setup handler, or is an internal temp file
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer func() { _ = gr.Close() }()
	tr := tar.NewReader(gr)
	var totalWritten int64
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			// tar EOF precedes the gzip footer. Read through gzip EOF to
			// detect truncation/CRC failure; permit conventional zero padding.
			var padding int64
			buf := make([]byte, 32*1024)
			for {
				n, readErr := gr.Read(buf)
				padding += int64(n)
				if padding > 1<<20 {
					return fmt.Errorf("excessive tar padding")
				}
				for _, b := range buf[:n] {
					if b != 0 {
						return fmt.Errorf("unexpected data after tar end")
					}
				}
				if readErr == io.EOF {
					return nil
				}
				if readErr != nil {
					return fmt.Errorf("validate gzip footer: %w", readErr)
				}
			}
		}
		if err != nil {
			return err
		}
		target := filepath.Join(destDir, hdr.Name) //nolint:gosec // guarded immediately below: rejected unless the cleaned target stays within destDir
		cleanDest := filepath.Clean(destDir) + string(os.PathSeparator)
		if !strings.HasPrefix(filepath.Clean(target)+string(os.PathSeparator), cleanDest) {
			return fmt.Errorf("invalid tar path: %s", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o750); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
				return err
			}
			outFile, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // target validated against destDir above
			if err != nil {
				return err
			}
			// Bound the copy to the remaining budget (+1 to detect overflow),
			// so a decompression bomb cannot write past maxDecompressedBytes.
			n, err := io.Copy(outFile, io.LimitReader(tr, maxDecompressedBytes-totalWritten+1))
			totalWritten += n
			if err != nil {
				_ = outFile.Close()
				return err
			}
			if err := outFile.Close(); err != nil {
				return err
			}
			if totalWritten > maxDecompressedBytes {
				return fmt.Errorf("archive exceeds maximum decompressed size of %d bytes", maxDecompressedBytes)
			}
		default:
			return fmt.Errorf("unsupported tar entry type %d", hdr.Typeflag)
		}
	}
}

// RestoreOpts holds callbacks for restore orchestration.
type RestoreOpts struct {
	SkipPreRestore   bool
	BeginMaintenance func() error
	QuiesceWorkers   func() error
	ResumeWorkers    func() error
	SetMaintenance   func(bool)
	ShutdownPool     func()
	StopScheduler    func()
	CloseDB          func() error
	ReconnectDB      func() (*bun.DB, error)
	RebuildServices  func(db *bun.DB) error
	ReinitMigrator   func(db *bun.DB) error
	SetAppState      func(state string)
	MaxMigration     string
	MinMigration     string
}

// RestoreBackup restores from a stored backup archive.
func (s *Service) RestoreBackup(backupID string, opts RestoreOpts) error {
	if err := validateBackupID(backupID); err != nil {
		return err
	}
	release, err := s.acquireOperation()
	if err != nil {
		return err
	}
	defer release()

	archivePath, err := s.GetBackupPath(backupID)
	if err != nil {
		return err
	}
	return s.doRestore(archivePath, backupID, opts)
}

// RestoreFromUpload validates an uploaded archive, publishes a private copy in the backup dir,
// then restores it. Returns the backup ID assigned to the uploaded archive.
func (s *Service) RestoreFromUpload(uploadedPath string, opts RestoreOpts) (string, error) {
	release, err := s.acquireOperation()
	if err != nil {
		return "", err
	}
	defer release()

	if err := os.MkdirAll(s.backupPath, 0o750); err != nil {
		return "", fmt.Errorf("create backup dir: %w", err)
	}
	for attempt := 0; attempt < 4; attempt++ {
		id, err := newBackupID()
		if err != nil {
			return "", err
		}
		destPath := filepath.Join(s.backupPath, id+".tar.gz")
		err = s.publishUploadedArchive(uploadedPath, destPath, opts)
		if errors.Is(err, errArchiveNameCollision) && attempt < 3 {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("publish uploaded archive: %w", err)
		}
		// The upload handler owns and cleans up its temporary source.
		// Keep it intact until publication succeeds.
		return id, s.doRestore(destPath, id, opts)
	}
	return "", errArchiveNameCollision
}

// RestoreFromArchive restores from an archive that already lives at its final
// location (typically inside the configured backup directory) without renaming
// or moving it. Unlike RestoreFromUpload — which "promotes" a temp upload to
// a timestamped name inside the backup dir — this method preserves the input
// path. Used by the setup-zone disk-restore handler so the operator's curated
// on-disk backup is not mutated by the restore operation.
//
// Returns a derived backup ID (the archive's filename without the .tar.gz
// suffix) and any error from the underlying restore.
func (s *Service) RestoreFromArchive(archivePath string, opts RestoreOpts) (string, error) {
	release, err := s.acquireOperation()
	if err != nil {
		return "", err
	}
	defer release()

	// Derive an ID from the filename for logging/return value. doRestore reads
	// directly from archivePath, so the file stays where it is.
	id := strings.TrimSuffix(filepath.Base(archivePath), ".tar.gz")
	return id, s.doRestore(archivePath, id, opts)
}

// restoreSQLPhaseError covers failures before or during SQL application.
// A lost connection or process timeout can make the commit result unknown;
// do not automatically overwrite the database with a second restore.
type restoreSQLPhaseError struct{ err error }

func (e *restoreSQLPhaseError) Error() string { return e.err.Error() }
func (e *restoreSQLPhaseError) Unwrap() error { return e.err }

// applyRestoreFromDir applies an already-extracted backup directory to the live
// database: it terminates existing connections, recreates the public schema,
// loads the SQL dump, restores cover art, then reconnects the pool and rebuilds
// dependent services. On success s.db points at the new pool.
//
// Failures after commit are returned to the caller, which must keep the
// maintenance gate closed. Atomic media promotion follows separately.
func (s *Service) applyRestoreFromDir(extractedDir string, conn DBConnParams, opts RestoreOpts, journal *RestoreJournal) error {
	terminateCmd := "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid();"
	if err := RunPsqlCommand(conn, terminateCmd); err != nil {
		return &restoreSQLPhaseError{err: fmt.Errorf("terminate connections: %w", err)}
	}

	sqlFile := filepath.Join(extractedDir, "database.sql")
	if journal == nil {
		// Legacy isolated rollback helper. Forward restores always supply a
		// durable journal; compensation will use a separate proof in B.3.3.
		if err := RunPsqlRestore(conn, sqlFile); err != nil {
			return &restoreSQLPhaseError{err: fmt.Errorf("psql restore transaction: %w", err)}
		}
	} else {
		if err := RunPsqlRestoreWithProof(conn, sqlFile, journal.Proof); err != nil {
			return &restoreSQLPhaseError{err: fmt.Errorf("psql restore transaction: %w", err)}
		}
		if err := s.verifyRestoreCommit(journal.Proof); err != nil {
			return fmt.Errorf("verify restore commit: %w", err)
		}
		if err := s.advanceRestoreJournal(journal, RestorePhaseCommitted); err != nil {
			return fmt.Errorf("persist committed restore: %w", err)
		}
	}

	coverArtSrc := filepath.Join(extractedDir, "cover_art")
	coverArtDst := filepath.Join(s.storagePath, "cover_art")
	if err := os.RemoveAll(coverArtDst); err != nil {
		return fmt.Errorf("remove old cover art: %w", err)
	}
	if _, err := os.Stat(coverArtSrc); err == nil {
		if _, _, err := copyDir(coverArtSrc, coverArtDst); err != nil {
			return fmt.Errorf("restore cover art: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect restored cover art: %w", err)
	}

	newDB, err := opts.ReconnectDB()
	if err != nil {
		return fmt.Errorf("reconnect DB: %w", err)
	}
	s.db = newDB

	if err := opts.RebuildServices(newDB); err != nil {
		return fmt.Errorf("rebuild services: %w", err)
	}

	if err := opts.ReinitMigrator(newDB); err != nil {
		return fmt.Errorf("reinit migrator: %w", err)
	}

	return nil
}

func (s *Service) doRestore(archivePath, backupID string, opts RestoreOpts) error {
	conn, err := ParseDatabaseURL(s.databaseURL)
	if err != nil {
		return fmt.Errorf("restore: parse DB URL: %w", err)
	}

	tmpDir, err := os.MkdirTemp("", "nexorious-restore-*")
	if err != nil {
		return fmt.Errorf("create restore staging dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	sourceName, err := s.journalSourceName(archivePath)
	if err != nil {
		return err
	}
	snapshot := filepath.Join(tmpDir, "source.tar.gz")
	digest, err := snapshotRestoreArchive(archivePath, snapshot)
	if err != nil {
		return fmt.Errorf("snapshot restore source: %w", err)
	}
	extraction := filepath.Join(tmpDir, "extracted")
	if err := os.Mkdir(extraction, 0o700); err != nil {
		return err
	}
	extractedDir, manifest, err := prepareVerifiedArchive(snapshot, extraction, opts.MaxMigration, opts.MinMigration)
	if err != nil {
		return fmt.Errorf("restore: validate: %w", err)
	}
	proof, err := NewRestoreProof(digest)
	if err != nil {
		return err
	}
	journal := RestoreJournal{
		Version:          1,
		Phase:            RestorePhasePrepared,
		Proof:            proof,
		SourceFile:       sourceName,
		MigrationVersion: manifest.MigrationVersion,
		Setup:            opts.SkipPreRestore,
	}

	if !opts.SkipPreRestore && !PgDumpAvailable() {
		return fmt.Errorf("restore: pre_restore requires pg_dump")
	}

	if (opts.QuiesceWorkers == nil) != (opts.ResumeWorkers == nil) {
		return errors.New("restore requires paired worker lifecycle callbacks")
	}

	// The production HTTP path supplies a request-bound admission/drain
	// callback. Direct isolated backup tests retain their existing callbacks.
	if opts.BeginMaintenance != nil {
		if err := opts.BeginMaintenance(); err != nil {
			return fmt.Errorf("%w: %w", ErrRestoreDrain, err)
		}
	}
	opts.SetMaintenance(true)

	// The HTTP gate is drained. Stop workers and periodic jobs before taking
	// the mandatory pre_restore snapshot, not after it.
	if opts.QuiesceWorkers != nil {
		if err := opts.QuiesceWorkers(); err != nil {
			opts.SetAppState("db_unavailable")
			return fmt.Errorf("restore: quiesce workers: %w", err)
		}
	}
	abortBeforeJournal := func(cause error) error {
		// No restore SQL or journal has been written. Resume the old worker
		// generation, but only reopen admission if that succeeds.
		if opts.ResumeWorkers != nil {
			if err := opts.ResumeWorkers(); err != nil {
				opts.SetAppState("db_unavailable")
				return errors.Join(cause, fmt.Errorf("restore: resume after preflight failure: %w", err))
			}
		}
		opts.SetMaintenance(false)
		return cause
	}
	var preRestoreID string
	if !opts.SkipPreRestore {
		pid, err := s.createBackupLocked("pre_restore")
		if err == nil {
			var path string
			path, err = s.GetBackupPath(pid)
			if err == nil {
				var manifest *Manifest
				manifest, err = s.ValidateArchive(path, true, opts.MaxMigration, opts.MinMigration)
				if err == nil && (pid == backupID || manifest.BackupType != "pre_restore") {
					err = fmt.Errorf("invalid pre_restore identity or type")
				}
			}
		}
		if err != nil {
			return abortBeforeJournal(fmt.Errorf("restore: required pre_restore failed: %w", err))
		}
		preRestoreID = pid
		path, err := s.GetBackupPath(pid)
		if err != nil {
			return abortBeforeJournal(err)
		}
		hash, _, err := checksumFile(path)
		if err != nil {
			return abortBeforeJournal(fmt.Errorf("hash pre_restore: %w", err))
		}
		journal.PreRestoreFile = filepath.Base(path)
		journal.PreRestoreSHA256 = hash
	}

	if err := writeRestoreJournal(s.backupPath, journal); err != nil {
		// A journal may already be durable despite a directory sync error.
		// Do not reopen or proceed until its state is resolved.
		opts.SetAppState("db_unavailable")
		return fmt.Errorf("persist prepared restore: %w", err)
	}

	opts.ShutdownPool()
	opts.StopScheduler()

	if err := opts.CloseDB(); err != nil {
		opts.SetAppState("db_unavailable")
		return fmt.Errorf("restore: close DB: %w", err)
	}
	if err := s.advanceRestoreJournal(&journal, RestorePhaseApplying); err != nil {
		opts.SetAppState("db_unavailable")
		return fmt.Errorf("persist applying restore: %w", err)
	}

	if err := s.applyRestoreFromDir(extractedDir, conn, opts, &journal); err != nil {
		// Keep input and pre_restore protected and the journal in its last
		// durable phase. Do not retry destructive SQL on an unknown result.
		opts.SetAppState("db_unavailable")
		slog.Error("restore failed; recovery required", logging.KeyErr, err, "pre_restore_id", preRestoreID)
		return err
	}
	// applyRestoreFromDir already reconnected and reinitialized migrations.
	if opts.ResumeWorkers != nil {
		if err := opts.ResumeWorkers(); err != nil {
			opts.SetAppState("db_unavailable")
			return fmt.Errorf("restore: resume workers: %w", err)
		}
	}
	if err := s.advanceRestoreJournal(&journal, RestorePhaseCompleted); err != nil {
		opts.SetAppState("db_unavailable")
		failure := fmt.Errorf("persist completed restore: %w", err)
		if opts.QuiesceWorkers != nil {
			if stopErr := opts.QuiesceWorkers(); stopErr != nil {
				return errors.Join(failure, fmt.Errorf("stop workers after journal failure: %w", stopErr))
			}
		}
		return failure
	}

	opts.SetMaintenance(false)

	slog.Info("restore completed", "backup_id", backupID)
	return nil
}

func (s *Service) handleRestoreFailure(originalErr error, preRestoreID string, conn DBConnParams, opts RestoreOpts) error {
	slog.Error("restore failed", logging.KeyErr, originalErr)

	if preRestoreID == "" {
		slog.Error("restore failed with no pre-restore backup — database may be inconsistent. Manual intervention required.",
			logging.KeyErr, originalErr)
		opts.SetAppState("db_unavailable")
		return originalErr
	}

	slog.Warn("attempting rollback to pre-restore backup", "pre_restore_id", preRestoreID)

	archivePath, err := s.GetBackupPath(preRestoreID)
	if err != nil {
		slog.Error("rollback failed: invalid pre-restore backup id", logging.KeyErr, err, "original_err", originalErr)
		opts.SetAppState("db_unavailable")
		return fmt.Errorf("restore failed AND rollback failed (invalid pre-restore id). Original: %w. Rollback: %v", originalErr, err)
	}
	tmpDir, err := os.MkdirTemp("", "nexorious-rollback-*")
	if err != nil {
		slog.Error("rollback failed: create temp dir", logging.KeyErr, err, "original_err", originalErr)
		opts.SetAppState("db_unavailable")
		return fmt.Errorf("restore failed AND rollback failed. Original: %w. Rollback: %v", originalErr, err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	extractedDir, manifest, err := prepareVerifiedArchive(archivePath, tmpDir, opts.MaxMigration, opts.MinMigration)
	if err == nil && manifest.BackupType != "pre_restore" {
		err = fmt.Errorf("rollback archive is not pre_restore")
	}
	if err != nil {
		slog.Error("rollback failed: validate archive", logging.KeyErr, err, "original_err", originalErr)
		opts.SetAppState("db_unavailable")
		return fmt.Errorf("restore failed AND rollback failed. Original: %w. Rollback: %v", originalErr, err)
	}

	if err := s.applyRestoreFromDir(extractedDir, conn, opts, nil); err != nil {
		slog.Error("FATAL: rollback restore also failed", "rollback_err", err, "original_err", originalErr,
			"pre_restore_path", archivePath)
		opts.SetAppState("db_unavailable")
		return fmt.Errorf("restore failed AND rollback failed. Original: %w. Rollback: %v. Pre-restore backup at: %s",
			originalErr, err, archivePath)
	}

	opts.SetMaintenance(false)
	slog.Warn("restore failed but successfully rolled back", "original_err", originalErr, "pre_restore_id", preRestoreID)
	return fmt.Errorf("restore failed: %w (rolled back to pre-restore backup)", originalErr)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src) //nolint:gosec // src/dst are internally-derived cover-art paths, not user input
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.Create(dst) //nolint:gosec // src/dst are internally-derived cover-art paths, not user input
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
