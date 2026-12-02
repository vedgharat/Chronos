-- +goose Up
CREATE TABLE upload_reservations (
  workspace text NOT NULL REFERENCES workspaces(id),
  id text NOT NULL,
  bytes bigint NOT NULL CHECK(bytes > 0),
  expires_at timestamptz NOT NULL,
  PRIMARY KEY(workspace,id)
);
CREATE INDEX queued_artifacts ON artifacts(workspace) WHERE status='queued';
ALTER TABLE workspaces ADD COLUMN evidence_bytes bigint NOT NULL DEFAULT 0 CHECK (evidence_bytes >= 0);
UPDATE workspaces w SET evidence_bytes=COALESCE((SELECT sum(a.size_bytes) FROM artifacts a WHERE a.workspace=w.id),0);

-- +goose Down
ALTER TABLE workspaces DROP COLUMN evidence_bytes;
DROP INDEX queued_artifacts;
DROP TABLE upload_reservations;
