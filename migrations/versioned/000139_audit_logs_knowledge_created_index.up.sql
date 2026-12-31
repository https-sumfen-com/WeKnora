DO $$ BEGIN RAISE NOTICE '[Migration 000139] Adding partial covering index on audit_logs for knowledge.created attribution...'; END $$;

-- Supports organization knowledge contribution attribution queries that locate
-- the earliest knowledge.created event per knowledge ID without scanning the
-- full audit_logs table now that retention defaults to indefinite (0).
-- Non-destructive: index-only, no CONCURRENTLY because golang-migrate executes
-- versioned migrations inside a transaction block.
CREATE INDEX IF NOT EXISTS idx_audit_logs_knowledge_created_target
    ON audit_logs (target_id, created_at ASC, id ASC)
    INCLUDE (actor_user_id)
    WHERE action = 'knowledge.created'
      AND scope_type = 'knowledge_base'
      AND target_type = 'knowledge';
