package desktop

import (
	"os"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/pgtest"
)

func TestMain(m *testing.M) {
	dsn, _, _ := db.DSN()
	os.Exit(pgtest.Run(dsn, m.Run))
}
