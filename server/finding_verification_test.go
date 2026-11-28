package server

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestFindingVerificationAPIAndGraphAgree(t *testing.T) {
	s, finding, request := trafficEvidenceServer(t)
	for _, tier := range []string{"clue", "pending", "verified"} {
		switch tier {
		case "pending":
			if _, err := s.m.pg.Exec(`UPDATE findings SET evidence='local proof', status='confirmed' WHERE id=$1`, finding.FindingID); err != nil {
				t.Fatal(err)
			}
		case "verified":
			r, c, created, err := s.m.pg.CreateFindingRetest(t.Context(), finding.FindingID, "local fixture")
			if err != nil || !created {
				t.Fatal(err)
			}
			if _, err := s.m.pg.StartFindingRetest(t.Context(), r.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.m.pg.RecordFindingRetestResult(t.Context(), c.ID, "reproduced", "local proof", "actual request/response"); err != nil {
				t.Fatal(err)
			}
			if err := s.m.pg.FinishFindingRetest(r.ID, "completed", ""); err != nil {
				t.Fatal(err)
			}
		}
		detail := request("GET", fmt.Sprintf("/api/exploration/findings/%d", finding.FindingID), "")
		var dto FindingDTO
		if detail.Code != 200 || json.Unmarshal(detail.Body.Bytes(), &dto) != nil || dto.Verification.Tier != tier {
			t.Fatalf("detail tier %s: %d %s", tier, detail.Code, detail.Body)
		}
		exported := request("GET", fmt.Sprintf("/api/exploration/findings/export?format=json&scope=selected&ids=%d", finding.FindingID), "")
		var items []FindingDTO
		if exported.Code != 200 || json.Unmarshal(exported.Body.Bytes(), &items) != nil || len(items) != 1 || items[0].Verification != dto.Verification {
			t.Fatalf("export: %d %s", exported.Code, exported.Body)
		}
		f, err := s.m.pg.GetFinding(finding.FindingID)
		if err != nil {
			t.Fatal(err)
		}
		if f.TaskID == nil || f.NodeID == nil {
			t.Fatal("fixture has no task graph")
		}
		meta, err := s.m.pg.FindingMetaByNodeID(*f.TaskID)
		if err != nil || meta[*f.NodeID].Verification != dto.Verification {
			t.Fatalf("graph meta differs: %+v %v", meta, err)
		}
		if tier == "pending" && f.Status != db.FindingConfirmed {
			t.Fatal("fixture lost manual confirmation")
		}
	}
}
