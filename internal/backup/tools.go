package backup

import (
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"time"
)

var (
	pgDumpAvailable bool
	psqlAvailable   bool
)

func CheckTools() {
	_, err := exec.LookPath("pg_dump")
	pgDumpAvailable = err == nil
	_, err = exec.LookPath("psql")
	psqlAvailable = err == nil
}

func PgDumpAvailable() bool { return pgDumpAvailable }
func PsqlAvailable() bool   { return psqlAvailable }

type DBConnParams struct {
	Host     string
	Port     string
	User     string
	Password string
	DBName   string
}

func ParseDatabaseURL(databaseURL string) (DBConnParams, error) {
	u, err := url.Parse(databaseURL)
	if err != nil {
		return DBConnParams{}, fmt.Errorf("parse database URL: %w", err)
	}
	port := u.Port()
	if port == "" {
		port = "5432"
	}
	password, _ := u.User.Password()
	dbName := ""
	if len(u.Path) > 1 {
		dbName = u.Path[1:]
	}
	return DBConnParams{
		Host:     u.Hostname(),
		Port:     port,
		User:     u.User.Username(),
		Password: password,
		DBName:   dbName,
	}, nil
}

func RunPgDump(conn DBConnParams, outputPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "pg_dump", //nolint:gosec // fixed binary; only validated DB-connection flag values are interpolated, not the command
		"--format=plain", "--no-owner", "--no-acl",
		"--exclude-schema=_rk_restore_control",
		"--host="+conn.Host, "--port="+conn.Port,
		"--username="+conn.User, "--dbname="+conn.DBName,
		"--file="+outputPath,
	)
	cmd.Env = append(cmd.Environ(), "PGPASSWORD="+conn.Password)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("pg_dump failed: %w\noutput: %s", err, output)
	}
	return nil
}

// RunPsqlFile runs a plain SQL script with fail-fast transaction semantics.
func RunPsqlFile(conn DBConnParams, sqlFilePath string) error {
	return runPsqlScript(conn, sqlFilePath, "", "")
}

// RunPsqlRestore resets public and loads the pg_dump script on the same
// connection and in the same transaction. The function variable is the
// existing command-injection pattern used by restore failure tests.
var RunPsqlRestore = func(conn DBConnParams, sqlFilePath string) error {
	return runPsqlScript(conn, sqlFilePath, restoreResetPublicSQL, restoreAuthInvalidationSQL)
}

const restoreResetPublicSQL = "DROP SCHEMA public CASCADE; CREATE SCHEMA public;"

func runPsqlScript(conn DBConnParams, sqlFilePath, prefix, suffix string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	args := []string{
		"--no-psqlrc", "--set=ON_ERROR_STOP=1", "--single-transaction",
		"--host=" + conn.Host, "--port=" + conn.Port,
		"--username=" + conn.User, "--dbname=" + conn.DBName,
	}
	if prefix != "" {
		args = append(args, "--command="+prefix)
	}
	args = append(args, "--file="+sqlFilePath)
	if suffix != "" {
		args = append(args, "--command="+suffix)
	}
	cmd := exec.CommandContext(ctx, "psql", args...) //nolint:gosec // fixed binary and internally derived arguments
	cmd.Env = append(cmd.Environ(), "PGPASSWORD="+conn.Password)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("psql transaction failed: %w\noutput: %s", err, output)
	}
	return nil
}

var RunPsqlCommand = func(conn DBConnParams, command string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "psql", //nolint:gosec // fixed binary; only validated DB-connection flag values are interpolated, not the command
		"--host="+conn.Host, "--port="+conn.Port,
		"--username="+conn.User, "--dbname="+conn.DBName,
		"--no-psqlrc", "--set=ON_ERROR_STOP=1",
		"--command="+command,
	)
	cmd.Env = append(cmd.Environ(), "PGPASSWORD="+conn.Password)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("psql command failed: %w\noutput: %s", err, output)
	}
	return nil
}
