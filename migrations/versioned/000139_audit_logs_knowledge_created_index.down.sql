DO $$ BEGIN RAISE NOTICE '[Migration 000139 down] Dropping idx_audit_logs_knowledge_created_target...'; END $$;

DROP INDEX IF EXISTS idx_audit_logs_knowledge_created_target;
