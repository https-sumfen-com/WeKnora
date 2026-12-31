package repository

import (
	"context"
	"database/sql"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

const (
	orgKnowledgeAuditScopeKB         = "knowledge_base"
	orgKnowledgeAuditTargetKnowledge = "knowledge"
)

// postgresOrgKnowledgeAttributionSQL selects each active knowledge row in the
// given knowledge bases and joins the earliest knowledge.created audit event
// (ordered by created_at ASC, id ASC) via DISTINCT ON, then resolves the actor
// against users without filtering users.deleted_at so historical contributors
// retain attribution.
const postgresOrgKnowledgeAttributionSQL = `
WITH active_k AS (
	SELECT k.id, k.created_at
	FROM knowledges k
	WHERE k.knowledge_base_id IN ?
	  AND k.deleted_at IS NULL
),
earliest_audit AS (
	SELECT DISTINCT ON (al.target_id)
		al.target_id,
		al.actor_user_id
	FROM audit_logs al
	JOIN active_k ak ON ak.id = al.target_id
	WHERE al.action = ?
	  AND al.scope_type = ?
	  AND al.target_type = ?
	ORDER BY al.target_id, al.created_at ASC, al.id ASC
)
SELECT
	ak.id AS knowledge_id,
	ak.created_at AS created_at,
	COALESCE(ea.actor_user_id, '') AS actor_user_id,
	COALESCE(u.id, '') AS matched_user_id,
	COALESCE(u.email, '') AS user_email
FROM active_k ak
LEFT JOIN earliest_audit ea ON ea.target_id = ak.id
LEFT JOIN users u ON ea.actor_user_id <> '' AND u.id = ea.actor_user_id
`

// sqliteOrgKnowledgeAttributionSQL is the SQLite-compatible equivalent of
// postgresOrgKnowledgeAttributionSQL using ROW_NUMBER() in place of DISTINCT ON.
const sqliteOrgKnowledgeAttributionSQL = `
WITH active_k AS (
	SELECT k.id, k.created_at
	FROM knowledges k
	WHERE k.knowledge_base_id IN ?
	  AND k.deleted_at IS NULL
),
ranked_audit AS (
	SELECT
		al.target_id,
		al.actor_user_id,
		ROW_NUMBER() OVER (
			PARTITION BY al.target_id
			ORDER BY al.created_at ASC, al.id ASC
		) AS rn
	FROM audit_logs al
	JOIN active_k ak ON ak.id = al.target_id
	WHERE al.action = ?
	  AND al.scope_type = ?
	  AND al.target_type = ?
),
earliest_audit AS (
	SELECT target_id, actor_user_id
	FROM ranked_audit
	WHERE rn = 1
)
SELECT
	ak.id AS knowledge_id,
	ak.created_at AS created_at,
	COALESCE(ea.actor_user_id, '') AS actor_user_id,
	COALESCE(u.id, '') AS matched_user_id,
	COALESCE(u.email, '') AS user_email
FROM active_k ak
LEFT JOIN earliest_audit ea ON ea.target_id = ak.id
LEFT JOIN users u ON ea.actor_user_id <> '' AND u.id = ea.actor_user_id
`

type orgKnowledgeStatsRepository struct {
	db *gorm.DB
}

// NewOrgKnowledgeStatsRepository creates a read-only repository for
// organization knowledge contribution statistics.
func NewOrgKnowledgeStatsRepository(db *gorm.DB) interfaces.OrgKnowledgeStatsRepository {
	return &orgKnowledgeStatsRepository{db: db}
}

func orgKnowledgeAttributionQueryAndTxOpts(dialectName string) (string, *sql.TxOptions) {
	if dialectName == "sqlite" {
		return sqliteOrgKnowledgeAttributionSQL, &sql.TxOptions{ReadOnly: true}
	}
	return postgresOrgKnowledgeAttributionSQL, &sql.TxOptions{
		Isolation: sql.LevelRepeatableRead,
		ReadOnly:  true,
	}
}

// ListKnowledgeAttributionByKBIDs queries active (non-soft-deleted) knowledges
// in the specified knowledge bases inside a read-only transaction and attaches
// the earliest knowledge.created audit actor and matched user email (including
// soft-deleted users).
func (r *orgKnowledgeStatsRepository) ListKnowledgeAttributionByKBIDs(
	ctx context.Context,
	kbIDs []string,
) ([]types.OrgKnowledgeAttributionRow, error) {
	if len(kbIDs) == 0 {
		return nil, nil
	}

	querySQL, txOpts := orgKnowledgeAttributionQueryAndTxOpts(r.db.Name())
	var rows []types.OrgKnowledgeAttributionRow
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return tx.Raw(
			querySQL,
			kbIDs,
			string(types.AuditActionKnowledgeCreated),
			orgKnowledgeAuditScopeKB,
			orgKnowledgeAuditTargetKnowledge,
		).Scan(&rows).Error
	}, txOpts)
	if err != nil {
		return nil, err
	}
	return rows, nil
}
