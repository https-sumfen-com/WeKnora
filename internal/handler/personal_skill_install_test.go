package handler

import (
	"archive/zip"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/skillbundle"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func personalBundleHandler(t *testing.T) (*PersonalMarketplaceHandler, *gorm.DB, string) {
	t.Helper()
	h, db := personalMarketplaceTestHandler(t)
	require.NoError(t, db.AutoMigrate(&types.PersonalSkillVersion{}, &types.PersonalSkillBuildTask{}, &types.PersonalSkillBuildLease{}))
	market := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(market, "skills"), 0o700))
	h.market = NewCustomMarketplaceHandler(market)
	image := "sandbox@sha256:" + strings.Repeat("b", 64)
	policy := skillbundle.Policy{InstallEnabled: true, BuildEnabled: true, RuntimeEnabled: true, BaseImage: image, BuildTimeout: time.Minute}
	storeDirectory := filepath.Join(t.TempDir(), "private")
	require.NoError(t, os.Mkdir(storeDirectory, 0o700))
	store, err := skillbundle.NewLocalStore(storeDirectory, skillbundle.StoreLimits{ObjectBytes: 4 << 20, AccountBytes: 16 << 20, TotalBytes: 32 << 20}, func(ctx context.Context) string { return types.PersonalMarketplaceUser(ctx) })
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	installer, err := service.NewPersonalSkillInstaller(policy, store, repository.NewPersonalSkillBundleRepository(db), repository.NewPersonalMarketplaceRepository(db), market,
		func(context.Context) (types.PersonalSkillBuildBackend, error) {
			return types.PersonalSkillBuildBackend{Format: 1, Provider: "docker", Host: "unix:///trusted/test.sock", Image: image}, nil
		})
	require.NoError(t, err)
	h.WithBundleInstaller(installer)
	return h, db, market
}

func publishedPersonalFixture(t *testing.T, market, id string, zipped bool) {
	t.Helper()
	files := map[string]string{"SKILL.md": "---\nname: " + id + "\ndescription: Test fixture\n---\nRun scripts/main.py and read refs/data.csv.", "scripts/main.py": "print('fixture')", "refs/data.csv": "cost\n125\n", "requirements.txt": "six==1.17.0\n"}
	if zipped {
		f, err := os.Create(filepath.Join(market, "skills", id+".zip"))
		require.NoError(t, err)
		w := zip.NewWriter(f)
		for name, content := range files {
			out, err := w.Create(id + "/" + name)
			require.NoError(t, err)
			_, err = out.Write([]byte(content))
			require.NoError(t, err)
		}
		require.NoError(t, w.Close())
		require.NoError(t, f.Close())
		return
	}
	for name, body := range files {
		target := filepath.Join(market, "skills", id, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o700))
		require.NoError(t, os.WriteFile(target, []byte(body), 0o600))
	}
}

func personalBundleResponse(t *testing.T, body []byte) (types.PersonalMarketplaceInstall, types.PersonalSkillBuildTask) {
	t.Helper()
	var response struct {
		Data types.PersonalMarketplaceInstall `json:"data"`
		Task types.PersonalSkillBuildTask     `json:"task"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	return response.Data, response.Task
}

func TestPersonalBundleHTTPPublishedSourcesAreAsyncPrivateAndImmutable(t *testing.T) {
	for _, zipped := range []bool{false, true} {
		t.Run(map[bool]string{false: "directory", true: "zip"}[zipped], func(t *testing.T) {
			h, db, market := personalBundleHandler(t)
			publishedPersonalFixture(t, market, "test-skill", zipped)
			path := "/personal/skill/test-skill"
			r := personalMarketplaceRequest(h, "a", http.MethodPost, path, `{}`)
			require.Equal(t, http.StatusAccepted, r.Code, r.Body.String())
			grant, task := personalBundleResponse(t, r.Body.Bytes())
			require.True(t, grant.SkillBundle)
			require.Empty(t, grant.ActiveVersionID, "queued is not executable")
			require.Equal(t, types.PersonalSkillQueued, task.Status)
			for _, secret := range []string{"source_object_json", "build_backend_json", "lease_token", "trusted/test.sock"} {
				require.NotContains(t, r.Body.String(), secret)
			}
			r = personalMarketplaceRequest(h, "a", http.MethodPost, path, `{}`)
			require.Equal(t, http.StatusAccepted, r.Code, r.Body.String())
			_, repeated := personalBundleResponse(t, r.Body.Bytes())
			require.Equal(t, task.ID, repeated.ID)
			var versions int64
			require.NoError(t, db.Model(&types.PersonalSkillVersion{}).Count(&versions).Error)
			require.EqualValues(t, 1, versions)
			for _, endpoint := range []string{"/tasks/" + task.ID, "/versions/" + task.VersionID + "/files", "/versions/" + task.VersionID + "/file?path=refs/data.csv"} {
				require.Equal(t, http.StatusNotFound, personalMarketplaceRequest(h, "b", http.MethodGet, endpoint, "").Code, endpoint)
				require.Equal(t, http.StatusForbidden, personalMarketplaceRequest(h, "", http.MethodGet, endpoint, "").Code, endpoint)
			}
			r = personalMarketplaceRequest(h, "a", http.MethodGet, "/personal?kind=skill", "")
			require.Equal(t, 200, r.Code)
			require.Contains(t, r.Body.String(), `"build_task":`)
			require.Contains(t, r.Body.String(), task.ID)
			if !zipped {
				require.NoError(t, os.WriteFile(filepath.Join(market, "skills", "test-skill", "refs", "data.csv"), []byte("changed"), 0o600))
			}
			r = personalMarketplaceRequest(h, "a", http.MethodGet, "/versions/"+task.VersionID+"/file?path=refs/data.csv", "")
			require.Equal(t, 200, r.Code, r.Body.String())
			require.Contains(t, r.Body.String(), "125")
			require.NotContains(t, r.Body.String(), "changed")
			require.Equal(t, 404, personalMarketplaceRequest(h, "a", http.MethodGet, "/versions/"+task.VersionID+"/file?path=../SKILL.md", "").Code)
			for _, body := range []string{`{"archive_base64":"payload"}`, `{"bundle_url":"https://untrusted.example/a.zip"}`, `{"inputs":{"url":"https://untrusted.example/a.zip"}}`, `{"sandbox_config_ids":["shared"]}`} {
				require.Equal(t, 400, personalMarketplaceRequest(h, "a", http.MethodPost, path, body).Code)
			}
			require.Equal(t, 404, personalMarketplaceRequest(h, "b", http.MethodPost, "/tasks/"+task.ID+"/cancel", `{}`).Code)
			require.Equal(t, 200, personalMarketplaceRequest(h, "a", http.MethodPost, "/tasks/"+task.ID+"/cancel", `{}`).Code)
			require.Equal(t, 202, personalMarketplaceRequest(h, "a", http.MethodPost, "/tasks/"+task.ID+"/retry", `{}`).Code)
			require.Equal(t, 200, personalMarketplaceRequest(h, "a", http.MethodDelete, path, "").Code)
			r = personalMarketplaceRequest(h, "a", http.MethodGet, "/tasks/"+task.ID, "")
			require.Contains(t, r.Body.String(), `"status":"cancelled"`)
			require.Equal(t, 404, personalMarketplaceRequest(h, "a", http.MethodGet, "/versions/"+task.VersionID+"/files", "").Code)
			require.Equal(t, 409, personalMarketplaceRequest(h, "a", http.MethodPost, "/tasks/"+task.ID+"/retry", `{}`).Code)
		})
	}
}

func TestPersonalBundleHTTPDisabledAndDangerousSourcesFailClosed(t *testing.T) {
	h, db, market := personalBundleHandler(t)
	publishedPersonalFixture(t, market, "reserved-runtime", false)
	require.NoError(t, os.MkdirAll(filepath.Join(market, "skills", "reserved-runtime", ".venv"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(market, "skills", "reserved-runtime", ".venv", "python"), []byte("untrusted"), 0o600))
	r := personalMarketplaceRequest(h, "a", http.MethodPost, "/personal/skill/reserved-runtime", `{}`)
	require.Equal(t, 400, r.Code, r.Body.String())
	var count int64
	require.NoError(t, db.Model(&types.PersonalSkillBuildTask{}).Count(&count).Error)
	require.Zero(t, count)
	h.WithBundleInstaller(nil)
	require.Equal(t, 503, personalMarketplaceRequest(h, "a", http.MethodGet, "/tasks/missing", "").Code)
}

func TestPersonalBundleHTTPLegacyUpgradeCanBeCancelledByUninstall(t *testing.T) {
	h, db, market := personalBundleHandler(t)
	publishedPersonalFixture(t, market, "legacy-skill", false)
	legacy := &types.PersonalMarketplaceInstall{ID: "legacy-install", OwnerUserID: "a", Kind: "skill", MarketplaceID: "legacy-skill", TenantID: 7, Name: "legacy-skill", Instructions: "previous ready instructions"}
	require.NoError(t, db.Create(legacy).Error)
	r := personalMarketplaceRequest(h, "a", http.MethodPost, "/personal/skill/legacy-skill", `{}`)
	require.Equal(t, 202, r.Code, r.Body.String())
	grant, task := personalBundleResponse(t, r.Body.Bytes())
	require.Equal(t, legacy.ID, grant.ID)
	require.False(t, grant.SkillBundle, "legacy active instructions remain usable during an upgrade")
	var stored types.PersonalMarketplaceInstall
	require.NoError(t, db.First(&stored, "id = ?", legacy.ID).Error)
	require.Equal(t, legacy.Instructions, stored.Instructions)
	r = personalMarketplaceRequest(h, "a", http.MethodGet, "/personal?kind=skill", "")
	require.Contains(t, r.Body.String(), task.ID, "show progress even while the old instruction version is active")
	require.Equal(t, 200, personalMarketplaceRequest(h, "a", http.MethodDelete, "/personal/skill/legacy-skill", "").Code)
	r = personalMarketplaceRequest(h, "a", http.MethodGet, "/tasks/"+task.ID, "")
	require.Contains(t, r.Body.String(), `"status":"cancelled"`)
}
