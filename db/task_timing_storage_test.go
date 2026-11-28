package db

import (
	"testing"
	"time"
)

func TestTaskTimingStorageAcceptsOnlyValidIntervals(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	task, err := d.CreateTask("timing validation", "local fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)
	now := time.Now().UTC()
	if _, err = d.Exec(`INSERT INTO task_timing_spans(task_id,kind,started_at,ended_at,outcome) VALUES($1,'model',$2,$3,'ok')`, task.ID, now, now.Add(time.Second)); err != nil {
		t.Fatalf("valid persisted interval rejected: %v", err)
	}
	for _, q := range []string{
		`INSERT INTO task_timing_spans(task_id,kind,started_at,ended_at) VALUES($1,'model',now(),now()-interval '1 second')`,
		`INSERT INTO task_timing_spans(task_id,kind,started_at) VALUES($1,'invalid',now())`,
	} {
		if _, err = d.Exec(q, task.ID); err == nil {
			t.Fatal("invalid interval accepted")
		}
	}
}
