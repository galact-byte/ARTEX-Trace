package agent

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Autumn-27/artex/traffic"
)

func (r clientTrafficInput) loadImportedCapture(ctx context.Context, store *traffic.Traffic, origin string) (clientTrafficSource, []byte, string, error) {
	source := clientTrafficSource{Platform: "external-capture", TaskID: RunInfoFrom(ctx).TaskID, Mode: "offline-import", State: "observed"}
	fail := func(err error) (clientTrafficSource, []byte, string, error) { return source, nil, "", err }
	hash, err := hex.DecodeString(r.CaptureSourceSHA256)
	if err != nil || len(hash) != 32 || r.AssessmentFile != "" || store == nil {
		return fail(errors.New("需要有效的外部来源 SHA-256，且不可同时指定 assessment_file"))
	}
	records := make(map[string]*traffic.CaptureSource, len(r.TrafficIDs))
	for _, id := range r.TrafficIDs {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		record, err := store.CaptureSource(id)
		if err != nil {
			return fail(err)
		}
		if record == nil || record.SHA256 != r.CaptureSourceSHA256 {
			return fail(fmt.Errorf("流量 %s 不属于指定外部来源", id))
		}
		observed := time.UnixMilli(record.CapturedAtMS).UTC()
		if source.ObservedAt.IsZero() || observed.Before(source.ObservedAt) {
			source.ObservedAt = observed
		}
		if source.CompletedAt.IsZero() || observed.After(source.CompletedAt) {
			source.CompletedAt = observed
		}
		records[id] = record
	}
	data, err := json.Marshal(map[string]any{"kind": "offline-import", "task_id": source.TaskID, "source_sha256": r.CaptureSourceSHA256, "records": records})
	if err != nil {
		return fail(err)
	}
	return source, data, origin, nil
}
