package agent

import (
	"encoding/json"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestAddIntentNotifiesOnlyForPersistedWork(t *testing.T) {
	d := testDB(t)
	defer d.Close()
	for _, tc := range []struct {
		name        string
		input       string
		wantCreated int
		wantNotices int
	}{
		{"single", `{"summary":"single direction"}`, 1, 1},
		{"batch", `{"intents":[{"summary":"first"},{"summary":"second"}]}`, 2, 1},
		{"partial", `{"intents":[{"summary":"valid"},{"summary":""}]}`, 1, 1},
		{"invalid", `{"intents":[{"summary":""},{"summary":"bad anchor","parent_ids":[9223372036854775807]}]}`, 0, 0},
		{"malformed", `{`, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task, err := d.CreateTask("dispatch fixture", "local-only", nil, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer d.DeleteTask(task.ID)
			store := d.Exploration(task.ExplorationID)
			tools := NewToolSet(store, "planner")
			notices := 0
			tools.SetNotify(func() {
				notices++
				intents, err := store.ListByKind(db.KindIntent, 10)
				if err != nil || len(intents) != tc.wantCreated {
					t.Errorf("notification before persisted batch: count=%d err=%v", len(intents), err)
				}
			})
			if _, err := tools.addIntent().Call(t.Context(), json.RawMessage(tc.input), nil); err != nil {
				t.Fatal(err)
			}
			intents, err := store.ListByKind(db.KindIntent, 10)
			if err != nil || len(intents) != tc.wantCreated || notices != tc.wantNotices {
				t.Fatalf("created=%d want=%d notices=%d want=%d err=%v", len(intents), tc.wantCreated, notices, tc.wantNotices, err)
			}
		})
	}
}
