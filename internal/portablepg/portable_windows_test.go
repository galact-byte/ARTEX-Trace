//go:build windows

package portablepg

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"golang.org/x/sys/windows"
)

func TestPortableDatabaseLifecycle(t *testing.T) {
	bin := os.Getenv("ARTEX_TEST_PG_BIN")
	if bin == "" {
		t.Skip("ARTEX_TEST_PG_BIN is required for the real portable PostgreSQL test")
	}
	testPortableDatabaseLifecycle(t, bin)
}

func TestPortableDatabaseUnicodeInstallation(t *testing.T) {
	bin := os.Getenv("ARTEX_TEST_PG_BIN")
	if bin == "" {
		t.Skip("ARTEX_TEST_PG_BIN is required for the real portable PostgreSQL test")
	}
	installation := filepath.Join(t.TempDir(), "安装 中文 😀 空格 !", "pgsql")
	if err := os.CopyFS(installation, os.DirFS(filepath.Dir(bin))); err != nil {
		t.Fatal(err)
	}
	testPortableDatabaseLifecycle(t, filepath.Join(installation, filepath.Base(bin)))
}

func testPortableDatabaseLifecycle(t *testing.T, bin string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "中文 😀 空格 !")
	t.Logf("system ANSI code page: %d", windows.GetACP())
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	startedAt := time.Now()
	run, err := Start(ctx, bin, root)
	if err != nil {
		t.Logf("startup elapsed=%s context=%v", time.Since(startedAt), ctx.Err())
		for _, name := range []string{"command.log", "postgres.log"} {
			if data, readErr := os.ReadFile(filepath.Join(root, name)); readErr == nil {
				t.Logf("PostgreSQL %s:\n%s", name, data)
			}
		}
		t.Fatal(err)
	}
	defer run.Close()
	db, err := sql.Open("pgx", run.DSN)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE sentinel(value text); INSERT INTO sentinel VALUES ('中文数据 retained')`); err != nil {
		t.Fatal(err)
	}
	if _, err := Start(ctx, bin, root); err == nil {
		t.Fatal("second owner acquired the same database")
	}
	_ = db.Close()
	if err := run.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Dir(run.pgRoot)); !os.IsNotExist(err) {
		t.Fatalf("closed database left temporary directory entry: %v", err)
	}
	if err := run.Close(); err != nil {
		t.Fatal(err)
	}
	run2, err := Start(ctx, bin, root)
	if err != nil {
		t.Fatal(err)
	}
	defer run2.Close()
	db, err = sql.Open("pgx", run2.DSN)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var value string
	if err := db.QueryRow(`SELECT value FROM sentinel`).Scan(&value); err != nil || value != "中文数据 retained" {
		t.Fatalf("restart value=%q err=%v", value, err)
	}
	var listen, auth, encoding string
	if err := db.QueryRow(`SHOW server_encoding`).Scan(&encoding); err != nil || encoding != "UTF8" {
		t.Fatalf("application encoding=%q err=%v", encoding, err)
	}
	if err := db.QueryRow(`SHOW listen_addresses`).Scan(&listen); err != nil || listen != "127.0.0.1" {
		t.Fatalf("listen=%q err=%v", listen, err)
	}
	if err := db.QueryRow(`SHOW password_encryption`).Scan(&auth); err != nil || auth != "scram-sha-256" {
		t.Fatalf("password encryption=%q err=%v", auth, err)
	}
	hba, err := os.ReadFile(filepath.Join(root, "pgdata", "pg_hba.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(hba), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") && strings.Contains(line, "trust") {
			t.Fatal("trust authentication enabled")
		}
	}
}

func TestPortableDatabaseRejectsUnownedData(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "user-file"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Start(t.Context(), t.TempDir(), root); err == nil {
		t.Fatal("accepted an unowned directory")
	}
	data, err := os.ReadFile(filepath.Join(root, "user-file"))
	if err != nil || string(data) != "keep" {
		t.Fatal("user file was changed")
	}
}
