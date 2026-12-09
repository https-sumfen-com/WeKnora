package repository

import (
	"database/sql"
	"os"
	"testing"

	_ "github.com/mattn/go-sqlite3"
	pg_query "github.com/pganalyze/pg_query_go/v6"
	"github.com/stretchr/testify/require"
)

func TestPersonalSkillPostgresMigrationSyntax(t *testing.T) {
	for _, name := range []string{"../../../migrations/versioned/000138_personal_skill_bundles.up.sql", "../../../migrations/versioned/000138_personal_skill_bundles.down.sql"} {
		body, err := os.ReadFile(name)
		require.NoError(t, err)
		_, err = pg_query.Parse(string(body))
		require.NoError(t, err, name)
	}
}

func TestPersonalSkillSQLiteMigrationKeepsLegacyGrantsAndGuardsOwner(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	require.NoError(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA foreign_keys=ON;
CREATE TABLE personal_marketplace_installs(id TEXT PRIMARY KEY, owner_user_id TEXT NOT NULL, kind TEXT NOT NULL, marketplace_id TEXT NOT NULL, name TEXT NOT NULL, instructions TEXT NOT NULL);
INSERT INTO personal_marketplace_installs VALUES('legacy','a','skill','demo','demo','known-good');`)
	require.NoError(t, err)
	up, err := os.ReadFile("../../../migrations/sqlite/000054_personal_skill_bundles.up.sql")
	require.NoError(t, err)
	_, err = db.Exec(string(up))
	require.NoError(t, err)
	var bundle bool
	var active, pending, instructions string
	require.NoError(t, db.QueryRow(`SELECT skill_bundle,active_version_id,pending_version_id,instructions FROM personal_marketplace_installs WHERE id='legacy'`).Scan(&bundle, &active, &pending, &instructions))
	require.False(t, bundle)
	require.Empty(t, active)
	require.Empty(t, pending)
	require.Equal(t, "known-good", instructions)
	_, err = db.Exec(`INSERT INTO personal_skill_versions(id,owner_user_id,install_id,name,content_hash,source_kind,source_object_json,manifest_json,status) VALUES('v1','a','legacy','demo','hash','zip','{}','{}','queued')`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO personal_skill_build_tasks(id,owner_user_id,install_id,version_id,status,deadline_at) VALUES('job','b','legacy','v1','queued',CURRENT_TIMESTAMP)`)
	require.Error(t, err, "foreign key must reject a cross-account version reference")
	_, err = db.Exec(`INSERT INTO personal_marketplace_installs VALUES('collision','a','skill','other','demo','bad',FALSE,'','')`)
	require.Error(t, err, "canonical skill name must be unique within one account")
	_, err = db.Exec(`INSERT INTO personal_skill_versions(id,owner_user_id,install_id,name,content_hash,source_kind,source_object_json,manifest_json,status) VALUES('bad','a','legacy','demo','hash','upload','{}','{}','queued')`)
	require.Error(t, err, "only published dir/zip source kinds are supported")
	down, err := os.ReadFile("../../../migrations/sqlite/000054_personal_skill_bundles.down.sql")
	require.NoError(t, err)
	tx, err := db.Begin()
	require.NoError(t, err)
	_, err = tx.Exec(string(down))
	require.Error(t, err, "downgrade must not destroy personal packages")
	require.NoError(t, tx.Rollback())
	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM personal_skill_versions WHERE id='v1'`).Scan(&count))
	require.Equal(t, 1, count)
}
