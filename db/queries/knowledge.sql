-- name: WorkspaceRevision :one
SELECT revision FROM workspaces WHERE id = $1;

-- name: LockWorkspaceRevision :one
SELECT revision FROM workspaces WHERE id = $1 FOR UPDATE;

-- name: KnowledgeAt :one
SELECT COALESCE(MAX(revision),0)::bigint FROM knowledge_revisions
WHERE workspace=$1 AND known_by <= $2;

-- name: InsertRevision :exec
INSERT INTO knowledge_revisions(workspace,revision,ingested_at) VALUES($1,$2,$3);

-- name: UpdateRevision :exec
UPDATE workspaces SET revision=$2 WHERE id=$1;

-- name: PublishKnowledgeTime :exec
UPDATE knowledge_revisions SET known_by=GREATEST(clock_timestamp(),
 (SELECT MAX(previous.known_by) FROM knowledge_revisions previous WHERE previous.workspace = $1))
WHERE workspace=$1 AND known_by IS NULL;

-- name: AppendAudit :exec
INSERT INTO audit_log(workspace,actor,action,target) VALUES($1,$2,$3,$4);
