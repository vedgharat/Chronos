-- +goose Up
UPDATE evidence_records
SET resource_key = resource_keys[1]
WHERE kind = 'coverage' AND body->>'status' = 'resource_not_recorded'
  AND cardinality(resource_keys) = 1 AND resource_key = '';

INSERT INTO resource_identities(workspace,id,account,region,resource_type)
SELECT DISTINCT workspace,resource_key,account,region,body->'resources'->0->>'type'
FROM evidence_records
WHERE kind = 'coverage' AND resource_key <> ''
ON CONFLICT DO NOTHING;

WITH first_marker AS (
    SELECT DISTINCT ON (workspace,resource_key)
        workspace,resource_key,revision,body->'resources'->0 AS resource
    FROM evidence_records
    WHERE kind = 'coverage' AND resource_key <> ''
    ORDER BY workspace,resource_key,revision,id
), bounds AS (
    SELECT m.*, existing.first_revision
    FROM first_marker m
    LEFT JOIN LATERAL (
        SELECT MIN(lower(known_during)) AS first_revision
        FROM resource_versions v
        WHERE (v.workspace,v.resource_key) = (m.workspace,m.resource_key)
    ) existing ON true
)
INSERT INTO resource_versions(workspace,resource_key,observed_during,known_during,state)
SELECT workspace,resource_key,tstzrange('0001-01-01T00:00:00Z',NULL,'[)'),
       int8range(revision,first_revision,'[)'),
       jsonb_build_object(
           'key',resource,
           'status','unknown',
           'provenance','unknown',
           'relationships','null'::jsonb,
           'evidence','[]'::jsonb,
           'unknown',jsonb_build_array('No configuration observation is eligible at this time.'::text)
       )
FROM bounds
WHERE first_revision IS NULL OR revision < first_revision;

DROP INDEX observations_by_key;
CREATE INDEX observations_by_scoped_key ON evidence_records(workspace,resource_key,observed_at,revision)
  WHERE resource_key <> '';

-- +goose Down
DROP INDEX observations_by_scoped_key;
CREATE INDEX observations_by_key ON evidence_records(workspace,resource_key,observed_at,revision)
  WHERE kind IN ('configuration','deletion');
