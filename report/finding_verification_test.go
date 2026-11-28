package report

import (
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

func TestFindingExportsShowVerificationProvenance(t *testing.T) {
	for _, tier := range []string{"clue", "pending", "verified"} {
		f := &db.DBFinding{ID: 1, Status: "confirmed", Severity: "low", Verification: db.FindingVerification{Tier: tier, RetestID: 7, Verdict: "fixed"}}
		want := map[string]string{"clue": "线索", "pending": "待核实", "verified": "已复验"}[tier]
		for name, text := range map[string]string{
			"single":  SingleFindingMarkdown(f, time.Now()),
			"summary": FindingsMarkdown([]*db.DBFinding{f}, time.Now()),
			"csv":     string(FindingsCSV([]*db.DBFinding{f})),
		} {
			if !strings.Contains(text, want) {
				t.Errorf("%s omitted tier %s", name, want)
			}
			if tier == "verified" && (!strings.Contains(text, "Agent 复测 #7") || !strings.Contains(text, "修复已验证")) {
				t.Errorf("%s omitted provenance: %s", name, text)
			}
		}
	}
}
