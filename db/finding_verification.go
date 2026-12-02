package db

// Verification is derived from immutable retest history, never from the editable
// triage state. A newer inconclusive or interrupted run supersedes an older one.
// Comparing the snapshot prevents a previous result from certifying new evidence.
const findingVerificationSQL = `COALESCE((
 SELECT jsonb_build_object(
  'tier', CASE WHEN r.status='completed' AND r.verdict IN ('reproduced','fixed')
   AND btrim(r.summary)<>'' AND btrim(r.evidence)<>''
   AND (r.snapshot->'finding') @> jsonb_build_object(
    'evidence_version', f.evidence_version, 'evidence', f.evidence,
    'summary', f.summary, 'asset_ids', f.asset_ids, 'vulnclass', f.vulnclass)
   THEN 'verified'
   WHEN btrim(f.evidence)<>'' OR EXISTS(SELECT 1 FROM finding_traffic_bindings b WHERE b.finding_id=f.id) THEN 'pending'
   ELSE 'clue' END,
  'retest_id', r.id, 'verdict', r.verdict)
 FROM finding_retests r WHERE r.finding_id=f.id ORDER BY r.id DESC LIMIT 1
), jsonb_build_object('tier', CASE
 WHEN btrim(f.evidence)<>'' OR EXISTS(SELECT 1 FROM finding_traffic_bindings b WHERE b.finding_id=f.id) THEN 'pending'
 ELSE 'clue' END))::text`

// FindingVerificationCounts covers every local finding node, not just the recent
// context window. Verified includes fixed results, so reproduced is kept separate.
type FindingVerificationCounts struct {
	Total      int `json:"total"`
	Clue       int `json:"clue"`
	Pending    int `json:"pending"`
	Verified   int `json:"verified"`
	Reproduced int `json:"reproduced"`
	Fixed      int `json:"fixed"`
}

func (s *ExplorationStore) FindingVerificationCounts() (FindingVerificationCounts, error) {
	var counts FindingVerificationCounts
	err := s.db.QueryRow(`WITH classified AS (
 SELECT (`+findingVerificationSQL+`)::jsonb AS v
 FROM exploration_nodes n LEFT JOIN findings f ON f.node_id=n.id
 WHERE n.exploration_id=$1 AND n.kind='finding'
 ) SELECT count(*),
 count(*) FILTER (WHERE v->>'tier'='clue'),
 count(*) FILTER (WHERE v->>'tier'='pending'),
 count(*) FILTER (WHERE v->>'tier'='verified'),
 count(*) FILTER (WHERE v->>'tier'='verified' AND v->>'verdict'='reproduced'),
 count(*) FILTER (WHERE v->>'tier'='verified' AND v->>'verdict'='fixed')
 FROM classified`, s.expID).Scan(&counts.Total, &counts.Clue, &counts.Pending, &counts.Verified, &counts.Reproduced, &counts.Fixed)
	return counts, err
}
