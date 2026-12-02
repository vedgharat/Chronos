-- +goose Up
ALTER TABLE exports ADD COLUMN byte_limit bigint NOT NULL DEFAULT 4294967296 CHECK (byte_limit > 0);
CREATE INDEX export_capacity ON exports(workspace) WHERE status IN ('queued','completed');

-- +goose Down
DROP INDEX export_capacity;
ALTER TABLE exports DROP COLUMN byte_limit;
