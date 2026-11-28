// Package pgtest isolates integration test suites without migrating a new
// database schema for every individual fixture.
package pgtest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// Run creates one temporary schema for a package. The supplied DSN must be a
// dedicated test database; the caller continues to own its existing schemas.
func Run(dsn string, tests func() int) int {
	if dsn == "" {
		return tests()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn, err := sql.Open("pgx", dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open integration database:", err)
		return 1
	}
	defer conn.Close()
	var id [12]byte
	if _, err := rand.Read(id[:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	schema := fmt.Sprintf("artex_suite_%x", id)
	if _, err := conn.ExecContext(ctx, `CREATE SCHEMA "`+schema+`"`); err != nil {
		fmt.Fprintln(os.Stderr, "create isolated test schema:", err)
		return 1
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(cleanup, `DROP SCHEMA "`+schema+`" CASCADE`); err != nil {
			fmt.Fprintln(os.Stderr, "remove isolated test schema:", err)
		}
	}()
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		q := u.Query()
		q.Set("search_path", schema)
		u.RawQuery = q.Encode()
		dsn = u.String()
	} else {
		dsn += " search_path=" + schema
	}
	old, had := os.LookupEnv("ARTEX_PG_DSN")
	if err := os.Setenv("ARTEX_PG_DSN", dsn); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() {
		if had {
			_ = os.Setenv("ARTEX_PG_DSN", old)
		} else {
			_ = os.Unsetenv("ARTEX_PG_DSN")
		}
	}()
	return tests()
}
