package db

import "testing"

func TestFindingVerificationTracksCurrentEvidenceAndLatestRetest(t *testing.T) {
	d, fid := retestDB(t)
	check := func(want string) {
		t.Helper()
		f, err := d.GetFinding(fid)
		if err != nil || f == nil {
			t.Fatalf("GetFinding: %v", err)
		}
		if f.Verification.Tier != want {
			t.Fatalf("verification=%+v, want %s", f.Verification, want)
		}
		exported, err := d.ListFindingsForExport(FindingFilter{}, []int64{fid})
		if err != nil || len(exported) != 1 || exported[0].Verification != f.Verification {
			t.Fatalf("export verification differs: %+v, %v", exported, err)
		}
		listed, err := d.ListFindings(100)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range listed {
			if item.ID == fid {
				if item.Verification != f.Verification {
					t.Fatalf("list verification differs: %+v", item.Verification)
				}
				return
			}
		}
		t.Fatal("finding missing from list")
	}
	check("pending")
	if _, err := d.SetFindingStatus(fid, FindingConfirmed); err != nil {
		t.Fatal(err)
	}
	check("pending")
	if _, err := d.Exec(`UPDATE findings SET evidence='' WHERE id=$1`, fid); err != nil {
		t.Fatal(err)
	}
	check("clue")
	if _, err := d.Exec(`UPDATE findings SET evidence='original evidence' WHERE id=$1`, fid); err != nil {
		t.Fatal(err)
	}
	finish := func(verdict string) int64 {
		t.Helper()
		r, c, created, err := d.CreateFindingRetest(t.Context(), fid, "verification test")
		if err != nil || !created {
			t.Fatalf("create retest: %v", err)
		}
		if ok, err := d.StartFindingRetest(t.Context(), r.ID); err != nil || !ok {
			t.Fatalf("start: %v", err)
		}
		if err := d.RecordFindingRetestResult(t.Context(), c.ID, verdict, "checked local fixture", "request and response recorded"); err != nil {
			t.Fatal(err)
		}
		check("pending")
		if err := d.FinishFindingRetest(r.ID, "completed", ""); err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	rid := finish("reproduced")
	check("verified")
	f, _ := d.GetFinding(fid)
	if f.Verification.RetestID != rid || f.Verification.Verdict != "reproduced" {
		t.Fatalf("missing provenance: %+v", f.Verification)
	}
	if _, err := d.Exec(`UPDATE findings SET evidence_version=evidence_version+1 WHERE id=$1`, fid); err != nil {
		t.Fatal(err)
	}
	check("pending")
	finish("fixed")
	check("verified")
	finish("inconclusive")
	check("pending")
	r, _, _, err := d.CreateFindingRetest(t.Context(), fid, "stopped test")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.FinishFindingRetest(r.ID, "stopped", "interrupted"); err != nil {
		t.Fatal(err)
	}
	check("pending")
}
