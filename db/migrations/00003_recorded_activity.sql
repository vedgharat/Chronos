-- +goose Up
CREATE TABLE finding_evaluations (
  workspace text NOT NULL,
  resource_key text NOT NULL,
  observed_at timestamptz NOT NULL,
  rule_id text NOT NULL,
  rule_version integer NOT NULL CHECK (rule_version > 0),
  knowledge_revision bigint NOT NULL,
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  result jsonb NOT NULL,
  PRIMARY KEY(workspace,resource_key,observed_at,rule_id,rule_version,knowledge_revision),
  FOREIGN KEY(workspace,resource_key) REFERENCES resource_identities(workspace,id),
  FOREIGN KEY(workspace,knowledge_revision) REFERENCES knowledge_revisions(workspace,revision)
);
CREATE INDEX finding_timeline ON finding_evaluations(workspace,observed_at DESC,recorded_at DESC);
CREATE INDEX artifact_submission_timeline ON artifacts(workspace,submitted_at DESC,id DESC);

CREATE TABLE investigation_annotations (
  workspace text NOT NULL,
  case_id text NOT NULL,
  id text NOT NULL,
  noted_at timestamptz NOT NULL,
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  actor text NOT NULL DEFAULT '',
  body text NOT NULL CHECK (octet_length(body) BETWEEN 1 AND 2000),
  PRIMARY KEY(workspace,case_id,id),
  FOREIGN KEY(workspace,case_id) REFERENCES investigations(workspace,id)
);
CREATE INDEX investigation_annotation_timeline ON investigation_annotations(workspace,noted_at DESC,recorded_at DESC);

INSERT INTO investigation_annotations(workspace,case_id,id,noted_at,recorded_at,body)
SELECT c.workspace,c.id,
       encode(sha256(convert_to(to_char((n->>'at')::timestamptz AT TIME ZONE 'UTC',
                  'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') || chr(31) || (n->>'text'),'UTF8')), 'hex'),
       (n->>'at')::timestamptz,c.updated_at,n->>'text'
FROM investigations c
CROSS JOIN LATERAL jsonb_array_elements(
    CASE WHEN jsonb_typeof(c.body->'notes')='array' THEN c.body->'notes' ELSE '[]'::jsonb END
) AS notes(n)
ON CONFLICT DO NOTHING;

-- +goose Down
DROP TABLE investigation_annotations,finding_evaluations;
DROP INDEX artifact_submission_timeline;
