package db

import (
	"errors"
	"sort"
	"time"
)

// TaskTimingStats describes recorded intervals, not the lifetime of a task.
// ByKindMs may overlap across kinds; ObservedMs counts their union once.
type TaskTimingStats struct {
	Scope          string           `json:"scope"`
	ActiveMs       int64            `json:"active_ms"`
	ObservedMs     int64            `json:"observed_ms"`
	UnattributedMs int64            `json:"unattributed_ms"`
	Unfinished     int              `json:"unfinished"`
	ByKindMs       map[string]int64 `json:"by_kind_ms"`
	CumulativeMs   map[string]int64 `json:"cumulative_ms"`
}

type timingInterval struct{ start, end time.Time }

func mergeTimingIntervals(spans []timingInterval) []timingInterval {
	sort.Slice(spans, func(i, j int) bool { return spans[i].start.Before(spans[j].start) })
	out := make([]timingInterval, 0, len(spans))
	for _, span := range spans {
		if len(out) == 0 || span.start.After(out[len(out)-1].end) {
			out = append(out, span)
			continue
		}
		if span.end.After(out[len(out)-1].end) {
			out[len(out)-1].end = span.end
		}
	}
	return out
}

func timingDuration(spans []timingInterval) time.Duration {
	var total time.Duration
	for _, span := range spans {
		total += span.end.Sub(span.start)
	}
	return total
}

func (d *DB) BeginTaskTiming(taskID int64, kind string, started time.Time) (int64, error) {
	var id int64
	err := d.QueryRow(`INSERT INTO task_timing_spans(task_id,kind,started_at) VALUES($1,$2,$3) RETURNING id`, taskID, kind, started).Scan(&id)
	return id, err
}

func (d *DB) EndTaskTiming(id int64, ended time.Time, outcome string) error {
	result, err := d.Exec(`UPDATE task_timing_spans SET ended_at=$2,outcome=$3 WHERE id=$1 AND ended_at IS NULL`, id, ended, outcome)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return errors.New("timing interval missing or already closed")
	}
	return nil
}

func (d *DB) TaskTiming(taskID int64) (TaskTimingStats, error) {
	stats := TaskTimingStats{Scope: "recorded_intervals_only", ByKindMs: map[string]int64{}, CumulativeMs: map[string]int64{}}
	rows, err := d.Query(`SELECT kind,started_at,ended_at FROM task_timing_spans WHERE task_id=$1 ORDER BY started_at,id`, taskID)
	if err != nil {
		return stats, err
	}
	defer rows.Close()
	byKind := map[string][]timingInterval{}
	var observed []timingInterval
	cumulative := map[string]time.Duration{}
	for rows.Next() {
		var kind string
		var start time.Time
		var end *time.Time
		if err = rows.Scan(&kind, &start, &end); err != nil {
			return stats, err
		}
		if end == nil {
			stats.Unfinished++
			continue
		}
		span := timingInterval{start, *end}
		byKind[kind] = append(byKind[kind], span)
		cumulative[kind] += end.Sub(start)
		if kind != "run" {
			observed = append(observed, span)
		}
	}
	if err = rows.Err(); err != nil {
		return stats, err
	}
	for kind, spans := range byKind {
		stats.ByKindMs[kind] = timingDuration(mergeTimingIntervals(spans)).Milliseconds()
		stats.CumulativeMs[kind] = cumulative[kind].Milliseconds()
	}
	active := mergeTimingIntervals(byKind["run"])
	observed = mergeTimingIntervals(observed)
	stats.ActiveMs = timingDuration(active).Milliseconds()
	stats.ObservedMs = timingDuration(observed).Milliseconds()
	// Subtract only measured overlap inside active intervals, not observations
	// outside them (e.g. a recorded call whose run boundary was lost in a crash).
	var covered time.Duration
	i, j := 0, 0
	for i < len(active) && j < len(observed) {
		start, end := active[i].start, active[i].end
		if observed[j].start.After(start) {
			start = observed[j].start
		}
		if observed[j].end.Before(end) {
			end = observed[j].end
		}
		if end.After(start) {
			covered += end.Sub(start)
		}
		if active[i].end.Before(observed[j].end) {
			i++
		} else {
			j++
		}
	}
	stats.UnattributedMs = (timingDuration(active) - covered).Milliseconds()
	return stats, nil
}
