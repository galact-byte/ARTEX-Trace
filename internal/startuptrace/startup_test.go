package startuptrace

import (
	"bytes"
	"errors"
	"log"
	"regexp"
	"strings"
	"testing"
)

func TestStageReportsStartAndFinishWithoutErrorSecrets(t *testing.T) {
	previous := log.Writer()
	defer log.SetOutput(previous)
	var output bytes.Buffer
	log.SetOutput(&output)
	for _, test := range []struct {
		name, status string
		err          error
	}{{"database.connect", "ok", nil}, {"database.schema", "error", errors.New("postgres://user:private-password@localhost/database")}} {
		output.Reset()
		finish := Begin(test.name)
		if !strings.Contains(output.String(), "stage="+test.name+" status=starting") {
			t.Fatalf("hung stages cannot be located: %s", output.String())
		}
		finish(test.err)
		want := regexp.MustCompile(`stage=` + regexp.QuoteMeta(test.name) + ` status=` + test.status + ` elapsed_ms=[0-9]+`)
		if !want.MatchString(output.String()) {
			t.Fatalf("missing completion timing: %s", output.String())
		}
		if strings.Contains(output.String(), "private-password") {
			t.Fatal("startup trace disclosed error credentials")
		}
	}
}
