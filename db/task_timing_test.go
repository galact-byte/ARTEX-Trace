package db

import (
	"encoding/json"
	"testing"
	"time"
)

// Catch missing persistence, overlap double-counting, cross-task leakage and loss on archive/restore.
func TestTaskTimingPersistenceAndArchive(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err = d.EnsureLLMRecordsTable(); err != nil {
		t.Fatal(err)
	}
	if err = d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	task, err := d.CreateTask("timing archive", "fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, span := range []struct {
		kind     string
		from, to int
	}{{"run", 0, 10}, {"model", 0, 6}, {"model", 2, 8}, {"tool", 6, 9}, {"backoff", 8, 9}, {"run", 20, 24}, {"tool", 20, 22}} {
		_, err = d.Exec(`INSERT INTO task_timing_spans(task_id,kind,started_at,ended_at,outcome) VALUES($1,$2,$3,$4,'ok')`, task.ID, span.kind, base.Add(time.Duration(span.from)*time.Second), base.Add(time.Duration(span.to)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err = d.Exec(`INSERT INTO task_timing_spans(task_id,kind,started_at) VALUES($1,'model',$2)`, task.ID, base.Add(23*time.Second)); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		got, err := d.TaskTiming(task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.ObservedMs != 11000 || got.ActiveMs != 14000 || got.UnattributedMs != 3000 || got.Unfinished != 1 || got.CumulativeMs["model"] != 12000 || got.ByKindMs["model"] != 8000 || got.ByKindMs["tool"] != 5000 {
			t.Fatalf("wrong timing aggregate: %+v", got)
		}
	}
	check()
	if err = d.SetPaused(task.ID, true); err != nil {
		t.Fatal(err)
	}
	job, err := d.QueueTaskArchive(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.ClaimTaskArchiveJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	snapshot, err := d.SnapshotTaskArchive(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	var rows []json.RawMessage
	if err = json.Unmarshal(snapshot.Tables["task_timing_spans"], &rows); err != nil || len(rows) != 8 {
		t.Fatalf("timing archive: %d %v", len(rows), err)
	}
	if err = d.CompleteTaskArchive(job.ID, snapshot, "timing-fixture.tar.zst", "fixture", 1, 1); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = d.QueryRow(`SELECT count(*) FROM task_timing_spans WHERE task_id=$1`, task.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("archive left rows: %d %v", count, err)
	}
	if _, err = d.QueueTaskArchiveRestore(job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = d.ClaimTaskArchiveJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = d.RestoreTaskArchive(job.ID, snapshot, 0); err != nil {
		t.Fatal(err)
	}
	check()
	if err = d.CompleteTaskArchiveRestore(job.ID); err != nil {
		t.Fatal(err)
	}
	// Exercise an actual legacy-format restore, not just absent metadata.
	job, err = d.QueueTaskArchive(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.ClaimTaskArchiveJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	delete(snapshot.Tables, "task_timing_spans")
	delete(snapshot.DataCounts, "task_timing_spans")
	if err = d.CompleteTaskArchive(job.ID, snapshot, "legacy-timing.tar.zst", "fixture", 1, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = d.QueueTaskArchiveRestore(job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = d.ClaimTaskArchiveJob(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = d.RestoreTaskArchive(job.ID, snapshot, 0); err != nil {
		t.Fatal(err)
	}
	legacy, err := d.TaskTiming(task.ID)
	if err != nil || legacy.Scope != "recorded_intervals_only" || legacy.ActiveMs != 0 || legacy.ObservedMs != 0 || legacy.Unfinished != 0 {
		t.Fatalf("legacy archive fabricated timing: %+v err=%v", legacy, err)
	}
	if err = d.DeleteTask(task.ID); err != nil {
		t.Fatal(err)
	}
	if err = d.QueryRow(`SELECT count(*) FROM task_timing_spans WHERE task_id=$1`, task.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("delete left rows: %d %v", count, err)
	}
}
