package repository

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const orgKnowledgeStatsTestDDL = `
CREATE TABLE IF NOT EXISTS users (
	id VARCHAR(36) PRIMARY KEY,
	username VARCHAR(100) NOT NULL,
	email VARCHAR(255) NOT NULL,
	deleted_at DATETIME
);

CREATE TABLE IF NOT EXISTS knowledges (
	id VARCHAR(36) PRIMARY KEY,
	tenant_id INTEGER NOT NULL,
	knowledge_base_id VARCHAR(36) NOT NULL,
	created_at DATETIME NOT NULL,
	deleted_at DATETIME
);

CREATE TABLE IF NOT EXISTS audit_logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	tenant_id INTEGER NOT NULL,
	actor_user_id VARCHAR(64) NOT NULL DEFAULT '',
	action VARCHAR(64) NOT NULL,
	scope_type VARCHAR(32) NOT NULL DEFAULT '',
	scope_id VARCHAR(64) NOT NULL DEFAULT '',
	target_type VARCHAR(32) NOT NULL DEFAULT '',
	target_id VARCHAR(64) NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL
);
`

func setupOrgKnowledgeStatsTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(orgKnowledgeStatsTestDDL).Error)
	return db
}

func TestOrgKnowledgeStatsRepository_QueryAndTxOptions(t *testing.T) {
	pgSQL, pgOpts := orgKnowledgeAttributionQueryAndTxOpts("postgres")
	require.Contains(t, pgSQL, "DISTINCT ON (al.target_id)")
	require.Contains(t, pgSQL, "ORDER BY al.target_id, al.created_at ASC, al.id ASC")
	require.Contains(t, pgSQL, "al.target_type = ?")
	require.NotContains(t, pgSQL, "u.deleted_at")
	require.NotNil(t, pgOpts)
	require.Equal(t, sql.LevelRepeatableRead, pgOpts.Isolation)
	require.True(t, pgOpts.ReadOnly)

	sqliteSQL, sqliteOpts := orgKnowledgeAttributionQueryAndTxOpts("sqlite")
	require.Contains(t, sqliteSQL, "ROW_NUMBER() OVER")
	require.Contains(t, sqliteSQL, "al.target_type = ?")
	require.NotContains(t, sqliteSQL, "u.deleted_at")
	require.NotNil(t, sqliteOpts)
	require.True(t, sqliteOpts.ReadOnly)
}

func TestOrgKnowledgeStatsRepository_ListKnowledgeAttributionByKBIDs(t *testing.T) {
	db := setupOrgKnowledgeStatsTestDB(t)
	repo := NewOrgKnowledgeStatsRepository(db)
	ctx := context.Background()

	// Empty KB slice short-circuits cleanly.
	emptyRows, err := repo.ListKnowledgeAttributionByKBIDs(ctx, nil)
	require.NoError(t, err)
	require.Empty(t, emptyRows)

	base := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	deletedAt := base.Add(24 * time.Hour)

	// Users: u-active (normal) and u-deleted (soft-deleted, must still attribute).
	require.NoError(t, db.Exec(
		`INSERT INTO users (id, username, email, deleted_at) VALUES (?, ?, ?, ?), (?, ?, ?, ?)`,
		"u-active", "alice", "alice@sumfen.com", nil,
		"u-deleted", "bob", "bob@sumfen.com", deletedAt,
	).Error)

	// Active & soft-deleted knowledges across kb-1, kb-2, and excluded kb-other.
	knowledges := []struct {
		id        string
		kbID      string
		createdAt time.Time
		deletedAt *time.Time
	}{
		{"k-dup", "kb-1", base.Add(1 * time.Hour), nil},
		{"k-tie", "kb-1", base.Add(2 * time.Hour), nil},
		{"k-soft-user", "kb-1", base.Add(3 * time.Hour), nil},
		{"k-no-audit", "kb-1", base.Add(4 * time.Hour), nil},
		{"k-empty-actor", "kb-2", base.Add(5 * time.Hour), nil},
		{"k-missing-user", "kb-2", base.Add(6 * time.Hour), nil},
		{"k-wrong-scope", "kb-2", base.Add(7 * time.Hour), nil},
		{"k-soft-deleted", "kb-1", base.Add(8 * time.Hour), &deletedAt},
		{"k-other-kb", "kb-other", base.Add(9 * time.Hour), nil},
	}
	for _, k := range knowledges {
		require.NoError(t, db.Exec(
			`INSERT INTO knowledges (id, tenant_id, knowledge_base_id, created_at, deleted_at) VALUES (?, ?, ?, ?, ?)`,
			k.id, 1, k.kbID, k.createdAt, k.deletedAt,
		).Error)
	}

	// Audit logs:
	// 1. k-dup: later row inserted first with smaller id, earlier timestamp inserted second -> earliest created_at wins.
	require.NoError(t, db.Exec(
		`INSERT INTO audit_logs (id, tenant_id, actor_user_id, action, scope_type, scope_id, target_type, target_id, created_at)
		 VALUES
		 (10, 1, 'u-deleted', 'knowledge.created', 'knowledge_base', 'kb-1', 'knowledge', 'k-dup', ?),
		 (11, 1, 'u-active',  'knowledge.created', 'knowledge_base', 'kb-1', 'knowledge', 'k-dup', ?),
		 -- k-tie: same timestamp -> smaller id (20) wins
		 (20, 1, 'u-active',  'knowledge.created', 'knowledge_base', 'kb-1', 'knowledge', 'k-tie', ?),
		 (21, 1, 'u-deleted', 'knowledge.created', 'knowledge_base', 'kb-1', 'knowledge', 'k-tie', ?),
		 -- k-soft-user: attributed to soft-deleted user u-deleted
		 (30, 1, 'u-deleted', 'knowledge.created', 'knowledge_base', 'kb-1', 'knowledge', 'k-soft-user', ?),
		 -- k-empty-actor: earliest row has empty actor, later row has u-active -> earliest empty actor wins (unattributed)
		 (40, 1, '',          'knowledge.created', 'knowledge_base', 'kb-2', 'knowledge', 'k-empty-actor', ?),
		 (41, 1, 'u-active',  'knowledge.created', 'knowledge_base', 'kb-2', 'knowledge', 'k-empty-actor', ?),
		 -- k-missing-user: actor does not exist in users table -> unattributed
		 (50, 1, 'api-key:9', 'knowledge.created', 'knowledge_base', 'kb-2', 'knowledge', 'k-missing-user', ?),
		 -- k-wrong-scope: wrong action, wrong scope_type, or wrong target_type (e.g. faq_entry) -> ignored (unattributed)
		 (60, 1, 'u-active',  'knowledge.updated', 'knowledge_base', 'kb-2', 'knowledge', 'k-wrong-scope', ?),
		 (61, 1, 'u-active',  'knowledge.created', 'tenant',         '1',    'knowledge', 'k-wrong-scope', ?),
		 (62, 1, 'u-active',  'knowledge.created', 'knowledge_base', 'kb-2', 'faq_entry', 'k-wrong-scope', ?),
		 -- k-soft-deleted: doc itself is soft-deleted -> must not appear
		 (70, 1, 'u-active',  'knowledge.created', 'knowledge_base', 'kb-1', 'knowledge', 'k-soft-deleted', ?)`,
		base.Add(2*time.Hour), base.Add(1*time.Hour),
		base.Add(2*time.Hour), base.Add(2*time.Hour),
		base.Add(3*time.Hour),
		base.Add(5*time.Hour), base.Add(6*time.Hour),
		base.Add(6*time.Hour),
		base.Add(7*time.Hour), base.Add(7*time.Hour), base.Add(7*time.Hour),
		base.Add(8*time.Hour),
	).Error)

	rows, err := repo.ListKnowledgeAttributionByKBIDs(ctx, []string{"kb-1", "kb-2"})
	require.NoError(t, err)
	require.Len(t, rows, 7, "should exclude soft-deleted doc and other-kb doc")

	byID := make(map[string]types.OrgKnowledgeAttributionRow, len(rows))
	for _, r := range rows {
		byID[r.KnowledgeID] = r
	}

	require.Equal(t, "u-active", byID["k-dup"].ActorUserID)
	require.Equal(t, "u-active", byID["k-dup"].MatchedUserID)
	require.Equal(t, "alice@sumfen.com", byID["k-dup"].UserEmail)

	require.Equal(t, "u-active", byID["k-tie"].ActorUserID)
	require.Equal(t, "u-active", byID["k-tie"].MatchedUserID)

	require.Equal(t, "u-deleted", byID["k-soft-user"].ActorUserID)
	require.Equal(t, "u-deleted", byID["k-soft-user"].MatchedUserID)
	require.Equal(t, "bob@sumfen.com", byID["k-soft-user"].UserEmail)

	require.Empty(t, byID["k-no-audit"].ActorUserID)
	require.Empty(t, byID["k-no-audit"].MatchedUserID)

	require.Empty(t, byID["k-empty-actor"].ActorUserID)
	require.Empty(t, byID["k-empty-actor"].MatchedUserID)

	require.Equal(t, "api-key:9", byID["k-missing-user"].ActorUserID)
	require.Empty(t, byID["k-missing-user"].MatchedUserID)
	require.Empty(t, byID["k-missing-user"].UserEmail)

	require.Empty(t, byID["k-wrong-scope"].ActorUserID)
	require.Empty(t, byID["k-wrong-scope"].MatchedUserID)
}
