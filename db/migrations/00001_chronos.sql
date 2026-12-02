-- +goose Up
CREATE EXTENSION IF NOT EXISTS btree_gist;

CREATE TABLE workspaces (
  id text PRIMARY KEY,
  name text NOT NULL,
  demo boolean NOT NULL DEFAULT false,
  revision bigint NOT NULL DEFAULT 0 CHECK (revision >= 0)
);
CREATE TABLE users (
  id text PRIMARY KEY,
  name text NOT NULL UNIQUE,
  password_hash bytea NOT NULL
);
CREATE TABLE memberships (
  workspace text REFERENCES workspaces(id),
  user_id text REFERENCES users(id),
  role text NOT NULL CHECK (role IN ('administrator','investigator','analyst')),
  PRIMARY KEY (workspace,user_id)
);
CREATE TABLE sessions (
  token_hash bytea PRIMARY KEY,
  user_id text REFERENCES users(id),
  csrf text NOT NULL,
  expires_at timestamptz NOT NULL
);
CREATE INDEX sessions_expiry ON sessions(expires_at);

CREATE TABLE knowledge_revisions (
  workspace text REFERENCES workspaces(id),
  revision bigint CHECK (revision > 0),
  ingested_at timestamptz NOT NULL,
  known_by timestamptz,
  PRIMARY KEY (workspace,revision)
);
CREATE INDEX knowledge_wall_time ON knowledge_revisions(workspace,known_by DESC,revision DESC)
  WHERE known_by IS NOT NULL;

CREATE TABLE artifacts (
  workspace text REFERENCES workspaces(id),
  id text,
  locator text NOT NULL,
  sha256 text NOT NULL CHECK (sha256 ~ '^[a-f0-9]{64}$'),
  size_bytes bigint NOT NULL CHECK (size_bytes >= 0),
  encoding text NOT NULL,
  submitted_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  submitter text NOT NULL,
  source text NOT NULL DEFAULT 'unidentified',
  integrity text NOT NULL DEFAULT 'unverified' CHECK (integrity IN ('unverified','verified','failed','unavailable')),
  status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','completed','failed','cancelled')),
  job_id bigint UNIQUE,
  revision bigint,
  summary jsonb,
  error text,
  PRIMARY KEY (workspace,id),
  FOREIGN KEY (workspace,revision) REFERENCES knowledge_revisions(workspace,revision)
);
CREATE INDEX artifacts_queue_order ON artifacts(workspace,id DESC);

CREATE TABLE evidence_records (
  workspace text NOT NULL,
  id text,
  provider text NOT NULL,
  source text NOT NULL,
  source_id text NOT NULL,
  account text NOT NULL,
  region text NOT NULL,
  kind text NOT NULL CHECK (kind IN ('audit','configuration','deletion','coverage','unsupported')),
  observed_at timestamptz,
  revision bigint NOT NULL,
  resource_key text NOT NULL,
  resource_keys text[] NOT NULL,
  fingerprint text NOT NULL,
  artifact_id text NOT NULL,
  body jsonb NOT NULL,
  PRIMARY KEY (workspace,id),
  FOREIGN KEY (workspace,revision) REFERENCES knowledge_revisions(workspace,revision),
  FOREIGN KEY (workspace,artifact_id) REFERENCES artifacts(workspace,id),
  UNIQUE (workspace,provider,source,account,region,source_id,fingerprint)
);
CREATE INDEX evidence_revision ON evidence_records(workspace,revision,kind);
CREATE INDEX audit_resources ON evidence_records USING gin(resource_keys) WHERE kind='audit';
CREATE INDEX observations_by_key ON evidence_records(workspace,resource_key,observed_at,revision)
  WHERE kind IN ('configuration','deletion');
CREATE INDEX record_timeline ON evidence_records(workspace,observed_at DESC,id DESC)
  WHERE observed_at IS NOT NULL;
CREATE INDEX recorder_timeline ON evidence_records(workspace,account,region,observed_at DESC,revision)
  WHERE kind='coverage';

CREATE TABLE record_occurrences (
  workspace text NOT NULL,
  artifact_id text NOT NULL,
  locator text NOT NULL,
  record_id text,
  disposition text NOT NULL CHECK (disposition IN ('accepted','duplicate','conflicting','unsupported','rejected')),
  reason text NOT NULL,
  PRIMARY KEY (workspace,artifact_id,locator),
  FOREIGN KEY (workspace,artifact_id) REFERENCES artifacts(workspace,id),
  FOREIGN KEY (workspace,record_id) REFERENCES evidence_records(workspace,id)
);
CREATE INDEX occurrences_by_record ON record_occurrences(workspace,record_id);

CREATE TABLE evidence_conflicts (
  workspace text NOT NULL,
  provider text NOT NULL,
  source text NOT NULL,
  account text NOT NULL,
  region text NOT NULL,
  source_id text NOT NULL,
  first_revision bigint NOT NULL,
  PRIMARY KEY (workspace,provider,source,account,region,source_id),
  FOREIGN KEY (workspace,first_revision) REFERENCES knowledge_revisions(workspace,revision)
);
CREATE TABLE resource_identities (
  workspace text REFERENCES workspaces(id),
  id text,
  account text NOT NULL,
  region text NOT NULL,
  resource_type text NOT NULL,
  PRIMARY KEY (workspace,id)
);
CREATE INDEX resource_scope ON resource_identities(workspace,account,region,resource_type,id);

CREATE TABLE projection_revisions (
  workspace text NOT NULL,
  revision bigint NOT NULL,
  affected_resources int NOT NULL CHECK (affected_resources >= 0),
  PRIMARY KEY (workspace,revision),
  FOREIGN KEY (workspace,revision) REFERENCES knowledge_revisions(workspace,revision)
);
CREATE TABLE resource_versions (
  workspace text NOT NULL,
  resource_key text NOT NULL,
  observed_during tstzrange NOT NULL CHECK (NOT isempty(observed_during) AND lower_inc(observed_during) AND NOT upper_inc(observed_during)),
  known_during int8range NOT NULL CHECK (NOT isempty(known_during) AND lower_inc(known_during) AND NOT upper_inc(known_during)),
  state jsonb NOT NULL,
  FOREIGN KEY (workspace,resource_key) REFERENCES resource_identities(workspace,id),
  EXCLUDE USING gist (workspace WITH =, resource_key WITH =, observed_during WITH &&, known_during WITH &&)
);
CREATE INDEX open_resource_versions ON resource_versions(workspace,resource_key) WHERE upper_inf(known_during);

CREATE TABLE relationship_versions (
  workspace text NOT NULL,
  resource_key text NOT NULL,
  target_key text NOT NULL,
  relationship_type text NOT NULL,
  observed_during tstzrange NOT NULL CHECK (NOT isempty(observed_during)),
  known_during int8range NOT NULL CHECK (NOT isempty(known_during)),
  edge jsonb NOT NULL,
  FOREIGN KEY (workspace,resource_key) REFERENCES resource_identities(workspace,id),
  EXCLUDE USING gist (workspace WITH =, resource_key WITH =, target_key WITH =, relationship_type WITH =,
    observed_during WITH &&, known_during WITH &&)
);
CREATE INDEX open_relationship_versions ON relationship_versions(workspace,resource_key) WHERE upper_inf(known_during);

CREATE TABLE investigations (
  workspace text REFERENCES workspaces(id),
  id text,
  version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
  title text NOT NULL,
  status text NOT NULL CHECK (status IN ('open','closed')),
  body jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (workspace,id)
);
CREATE TABLE exports (
  workspace text NOT NULL,
  id text,
  investigation_id text NOT NULL,
  requested_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  case_version bigint NOT NULL,
  report jsonb NOT NULL,
  status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','completed','failed')),
  job_id bigint UNIQUE,
  sha256 text,
  size_bytes bigint,
  error text,
  PRIMARY KEY (workspace,id),
  FOREIGN KEY (workspace,investigation_id) REFERENCES investigations(workspace,id)
);
CREATE INDEX exports_by_case ON exports(workspace,investigation_id,id DESC);
CREATE TABLE integrity_checks (
  workspace text NOT NULL,
  artifact_id text NOT NULL,
  job_id bigint NOT NULL UNIQUE,
  status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','verified','failed','unavailable')),
  PRIMARY KEY (workspace,artifact_id,job_id),
  FOREIGN KEY (workspace,artifact_id) REFERENCES artifacts(workspace,id)
);
CREATE TABLE audit_log (
  workspace text REFERENCES workspaces(id),
  id bigint GENERATED ALWAYS AS IDENTITY,
  occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  actor text NOT NULL,
  action text NOT NULL,
  target text NOT NULL,
  PRIMARY KEY (workspace,id)
);

-- +goose Down
DROP TABLE audit_log,integrity_checks,exports,investigations,relationship_versions,resource_versions,projection_revisions,resource_identities,evidence_conflicts,record_occurrences,evidence_records,artifacts,knowledge_revisions,sessions,memberships,users,workspaces CASCADE;
