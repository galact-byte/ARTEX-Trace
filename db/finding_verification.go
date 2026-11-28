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
