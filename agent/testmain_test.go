package agent

import (
	"os"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/miniappcapture"
	"github.com/Autumn-27/artex/internal/pgtest"
)

func TestMain(m *testing.M) {
	if handled, code := miniappcapture.RunHelper(os.Args[1:]); handled {
		os.Exit(code)
	}
	dsn, _, _ := db.DSN()
	os.Exit(pgtest.Run(dsn, m.Run))
}
