CREATE INDEX IF NOT EXISTS idx_audit_logs_knowledge_created_target
    ON audit_logs (action, scope_type, target_type, target_id, created_at ASC, id ASC);
