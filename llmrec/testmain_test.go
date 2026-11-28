package llmrec

import (
	"os"
	"testing"

	"github.com/Autumn-27/artex/internal/pgtest"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Run(os.Getenv("ARTEX_PG_DSN"), m.Run))
}
