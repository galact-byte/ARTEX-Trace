package db

import (
	"os"
	"testing"

	"github.com/Autumn-27/artex/internal/pgtest"
)

func TestMain(m *testing.M) {
	dsn, _, _ := DSN()
	os.Exit(pgtest.Run(dsn, m.Run))
}
