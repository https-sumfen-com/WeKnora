package handler

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/gin-gonic/gin"
)

const (
	marketplaceEnvDir       = "WEKNORA_MARKETPLACE_DIR"
	marketplaceMaxIconBytes = 64 << 10 // 64 KiB inline data URI cap
	marketplaceDefaultOrder = 100
)

var marketplaceSafeIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

// MarketplaceSkillManifest defines optional UI metadata in manifest.json (or <stem>.json for zip bundles).
type MarketplaceSkillManifest struct {
	Title       string   `json:"title"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Category    string   `json:"category"`
	Tags        []string `json:"tags"`
	Featured    bool     `json:"featured"`
	Version     string   `json:"version"`
	Author      string   `json:"author"`
	Icon        string   `json:"icon"`
	Order       *int     `json:"order"`
}

// MarketplaceSkillItem is returned by GET /api/v1/marketplace/skills.
type MarketplaceSkillItem struct {
	ID          string   `json:"id"`
	SkillName   string   `json:"skill_name"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Category    string   `json:"category"`
	Tags        []string `json:"tags"`
	Featured    bool     `json:"featured"`
	Version     string   `json:"version,omitempty"`
	Author      string   `json:"author,omitempty"`
	IconDataURL string   `json:"icon_data_url,omitempty"`
	SourceKind  string   `json:"source_kind"` // "dir" | "zip"
	HasScripts  bool     `json:"has_scripts"`
	Order       int      `json:"order"`
}

// MarketplaceSkillDetail is returned by GET /api/v1/marketplace/skills/:id/detail.
type MarketplaceSkillDetail struct {
	ID       string   `json:"id"`
	Markdown string   `json:"markdown"`
	Files    []string `json:"files"`
}

// MarketplaceMCPInputField declares a user-supplied field collected before calling POST /api/v1/mcp-services.
type MarketplaceMCPInputField struct {
	Key          string `json:"key"`
	Label        string `json:"label"`
	Placeholder  string `json:"placeholder,omitempty"`
	DefaultValue string `json:"default_value,omitempty"`
	AutoSource   string `json:"auto_source,omitempty"`
	Secret       bool   `json:"secret,omitempty"`
	Required     bool   `json:"required,omitempty"`
}

// MarketplaceMCPTemplate is the JSON schema for files under marketplace/mcp/.
type MarketplaceMCPTemplate struct {
	ID                string                     `json:"id"`
	Title             string                     `json:"title"`
	Name              string                     `json:"name"`
	Description       string                     `json:"description"`
	UsageInstructions string                     `json:"usage_instructions,omitempty"`
	Category          string                     `json:"category"`
	Tags              []string                   `json:"tags"`
	Featured          bool                       `json:"featured"`
	Author            string                     `json:"author,omitempty"`
	Icon              string                     `json:"icon,omitempty"`
	Order             *int                       `json:"order,omitempty"`
	TransportType     string                     `json:"transport_type"`
	URL               string                     `json:"url,omitempty"`
	Headers           map[string]string          `json:"headers,omitempty"`
	AuthConfig        map[string]any             `json:"auth_config,omitempty"`
	AdvancedConfig    map[string]any             `json:"advanced_config,omitempty"`
	StdioConfig       map[string]any             `json:"stdio_config,omitempty"`
	EnvVars           map[string]string          `json:"env_vars,omitempty"`
	RequiredInputs    []MarketplaceMCPInputField `json:"required_inputs,omitempty"`
}

// MarketplaceMCPItem is returned by GET /api/v1/marketplace/mcp.
type MarketplaceMCPItem struct {
	ID                string                     `json:"id"`
	Title             string                     `json:"title"`
	Name              string                     `json:"name"`
	Description       string                     `json:"description"`
	UsageInstructions string                     `json:"usage_instructions,omitempty"`
	Category          string                     `json:"category"`
	Tags              []string                   `json:"tags"`
	Featured          bool                       `json:"featured"`
	Author            string                     `json:"author,omitempty"`
	IconDataURL       string                     `json:"icon_data_url,omitempty"`
	Order             int                        `json:"order"`
	TransportType     string                     `json:"transport_type"`
	URL               string                     `json:"url,omitempty"`
	Headers           map[string]string          `json:"headers,omitempty"`
	AuthConfig        map[string]any             `json:"auth_config,omitempty"`
	AdvancedConfig    map[string]any             `json:"advanced_config,omitempty"`
	StdioConfig       map[string]any             `json:"stdio_config,omitempty"`
	EnvVars           map[string]string          `json:"env_vars,omitempty"`
	RequiredInputs    []MarketplaceMCPInputField `json:"required_inputs,omitempty"`
}

// CustomMarketplaceHandler serves read-only scanned skill & MCP marketplace catalogs
// from a mounted host directory. Installations always go through official WeKnora APIs.
type CustomMarketplaceHandler struct {
	rootDir string
}

// NewCustomMarketplaceHandler creates a marketplace handler. When rootDir is empty,
// it resolves WEKNORA_MARKETPLACE_DIR or falls back to ./marketplace / /app/marketplace.
func NewCustomMarketplaceHandler(rootDir string) *CustomMarketplaceHandler {
	return &CustomMarketplaceHandler{rootDir: strings.TrimSpace(rootDir)}
}

// PublishedMarketplaceDirectory is the trusted platform source shared by
// listing and personal installation. It is never derived from request data.
func PublishedMarketplaceDirectory() string {
	return NewCustomMarketplaceHandler("").resolveRootDir()
}

func (h *CustomMarketplaceHandler) resolveRootDir() string {
	if h.rootDir != "" {
		return h.rootDir
	}
	if envDir := strings.TrimSpace(os.Getenv(marketplaceEnvDir)); envDir != "" {
		return envDir
	}
	candidates := []string{"marketplace", "/app/marketplace"}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c
		}
	}
	return "marketplace"
}

// ListSkills handles GET /api/v1/marketplace/skills.
func (h *CustomMarketplaceHandler) ListSkills(c *gin.Context) {
	items, err := h.scanSkills()
	if err != nil {
		_ = c.Error(apperrors.NewInternalServerError("failed to scan skill marketplace").WithDetails(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    items,
	})
}

// DownloadSkillBundle handles GET /api/v1/marketplace/skills/:id/bundle.
func (h *CustomMarketplaceHandler) DownloadSkillBundle(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	if !marketplaceSafeIDRe.MatchString(id) {
		_ = c.Error(apperrors.NewBadRequestError("invalid marketplace skill id"))
		return
	}

	skillsDir := filepath.Join(h.resolveRootDir(), "skills")
	dirPath := filepath.Join(skillsDir, id)
	if st, err := os.Stat(dirPath); err == nil && st.IsDir() {
		if _, err := os.Stat(filepath.Join(dirPath, "SKILL.md")); err == nil {
			archive, err := packSkillDirToZip(dirPath)
			if err != nil {
				_ = c.Error(apperrors.NewInternalServerError("failed to pack skill bundle").WithDetails(err.Error()))
				return
			}
			c.Header("Content-Disposition", `attachment; filename="`+id+`.zip"`)
			c.Data(http.StatusOK, "application/zip", archive)
			return
		}
	}

	zipPath := filepath.Join(skillsDir, id+".zip")
	if st, err := os.Stat(zipPath); err == nil && !st.IsDir() {
		data, err := os.ReadFile(zipPath)
		if err != nil {
			_ = c.Error(apperrors.NewInternalServerError("failed to read skill zip").WithDetails(err.Error()))
			return
		}
		c.Header("Content-Disposition", `attachment; filename="`+id+`.zip"`)
		c.Data(http.StatusOK, "application/zip", data)
		return
	}

	_ = c.Error(apperrors.NewNotFoundError("marketplace skill not found"))
}

// GetSkillDetail handles GET /api/v1/marketplace/skills/:id/detail.
func (h *CustomMarketplaceHandler) GetSkillDetail(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	if !marketplaceSafeIDRe.MatchString(id) {
		_ = c.Error(apperrors.NewBadRequestError("invalid marketplace skill id"))
		return
	}

	skillsDir := filepath.Join(h.resolveRootDir(), "skills")
	dirPath := filepath.Join(skillsDir, id)
	if st, err := os.Stat(dirPath); err == nil && st.IsDir() {
		rawMD, err := os.ReadFile(filepath.Join(dirPath, "SKILL.md"))
		if err == nil {
			files := listSkillDirBundleFiles(dirPath)
			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"data": MarketplaceSkillDetail{
					ID:       id,
					Markdown: stripSkillFrontmatter(string(rawMD)),
					Files:    files,
				},
			})
			return
		}
	}

	zipPath := filepath.Join(skillsDir, id+".zip")
	if st, err := os.Stat(zipPath); err == nil && !st.IsDir() {
		md, files, ok := readSkillDetailFromZip(zipPath)
		if ok {
			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"data": MarketplaceSkillDetail{
					ID:       id,
					Markdown: stripSkillFrontmatter(md),
					Files:    files,
				},
			})
			return
		}
	}

	_ = c.Error(apperrors.NewNotFoundError("marketplace skill not found"))
}

// ListMCP handles GET /api/v1/marketplace/mcp.
func (h *CustomMarketplaceHandler) ListMCP(c *gin.Context) {
	items, err := h.scanMCP()
	if err != nil {
		_ = c.Error(apperrors.NewInternalServerError("failed to scan mcp marketplace").WithDetails(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    items,
	})
}

func (h *CustomMarketplaceHandler) scanSkills() ([]MarketplaceSkillItem, error) {
	skillsDir := filepath.Join(h.resolveRootDir(), "skills")
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []MarketplaceSkillItem{}, nil
		}
		return nil, err
	}

	seen := make(map[string]struct{})
	items := make([]MarketplaceSkillItem, 0, len(entries))

	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		fullPath := filepath.Join(skillsDir, name)
		if entry.IsDir() {
			if !marketplaceSafeIDRe.MatchString(name) {
				continue
			}
			item, ok := readSkillFromDir(name, fullPath)
			if !ok {
				continue
			}
			seen[item.ID] = struct{}{}
			items = append(items, item)
			continue
		}
		if strings.HasSuffix(strings.ToLower(name), ".zip") {
			stem := name[:len(name)-4]
			if !marketplaceSafeIDRe.MatchString(stem) {
				continue
			}
			if _, exists := seen[stem]; exists {
				continue
			}
			item, ok := readSkillFromZip(stem, fullPath, skillsDir)
			if !ok {
				continue
			}
			seen[item.ID] = struct{}{}
			items = append(items, item)
		}
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].Featured != items[j].Featured {
			return items[i].Featured
		}
		if items[i].Order != items[j].Order {
			return items[i].Order < items[j].Order
		}
		return strings.ToLower(items[i].Title) < strings.ToLower(items[j].Title)
	})

	return items, nil
}

func readSkillFromDir(id, dirPath string) (MarketplaceSkillItem, bool) {
	skillMDBytes, err := os.ReadFile(filepath.Join(dirPath, "SKILL.md"))
	if err != nil {
		return MarketplaceSkillItem{}, false
	}
	fmName, fmDesc, fmVersion := parseSkillFrontmatter(string(skillMDBytes))

	var manifest MarketplaceSkillManifest
	if raw, err := os.ReadFile(filepath.Join(dirPath, "manifest.json")); err == nil {
		_ = json.Unmarshal(raw, &manifest)
	}

	skillName := firstNonEmpty(fmName, manifest.Name, id)
	title := firstNonEmpty(manifest.Title, skillName)
	desc := firstNonEmpty(manifest.Description, fmDesc)
	version := firstNonEmpty(manifest.Version, fmVersion)
	category := strings.TrimSpace(manifest.Category)
	order := marketplaceDefaultOrder
	if manifest.Order != nil {
		order = *manifest.Order
	}

	hasScripts := false
	if st, err := os.Stat(filepath.Join(dirPath, "scripts")); err == nil && st.IsDir() {
		hasScripts = true
	}

	iconDataURL := loadIconDataURL(dirPath, manifest.Icon)

	return MarketplaceSkillItem{
		ID:          id,
		SkillName:   skillName,
		Title:       title,
		Description: desc,
		Category:    category,
		Tags:        nonNilSlice(manifest.Tags),
		Featured:    manifest.Featured,
		Version:     version,
		Author:      strings.TrimSpace(manifest.Author),
		IconDataURL: iconDataURL,
		SourceKind:  "dir",
		HasScripts:  hasScripts,
		Order:       order,
	}, true
}

func readSkillFromZip(id, zipPath, skillsDir string) (MarketplaceSkillItem, bool) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return MarketplaceSkillItem{}, false
	}
	defer func() { _ = zr.Close() }()

	var skillMD string
	hasScripts := false
	for _, f := range zr.File {
		clean := path.Clean(strings.ReplaceAll(f.Name, "\\", "/"))
		parts := strings.Split(clean, "/")
		if len(parts) > 0 && parts[len(parts)-1] == "SKILL.md" && len(parts) <= 2 {
			if rc, err := f.Open(); err == nil {
				if data, err := io.ReadAll(io.LimitReader(rc, 256<<10)); err == nil {
					skillMD = string(data)
				}
				_ = rc.Close()
			}
		}
		for _, p := range parts {
			if p == "scripts" {
				hasScripts = true
			}
		}
	}
	if skillMD == "" {
		return MarketplaceSkillItem{}, false
	}

	fmName, fmDesc, fmVersion := parseSkillFrontmatter(skillMD)
	var manifest MarketplaceSkillManifest
	if raw, err := os.ReadFile(filepath.Join(skillsDir, id+".json")); err == nil {
		_ = json.Unmarshal(raw, &manifest)
	}

	skillName := firstNonEmpty(fmName, manifest.Name, id)
	title := firstNonEmpty(manifest.Title, skillName)
	desc := firstNonEmpty(manifest.Description, fmDesc)
	version := firstNonEmpty(manifest.Version, fmVersion)
	order := marketplaceDefaultOrder
	if manifest.Order != nil {
		order = *manifest.Order
	}

	iconDataURL := loadIconDataURL(skillsDir, manifest.Icon)

	return MarketplaceSkillItem{
		ID:          id,
		SkillName:   skillName,
		Title:       title,
		Description: desc,
		Category:    strings.TrimSpace(manifest.Category),
		Tags:        nonNilSlice(manifest.Tags),
		Featured:    manifest.Featured,
		Version:     version,
		Author:      strings.TrimSpace(manifest.Author),
		IconDataURL: iconDataURL,
		SourceKind:  "zip",
		HasScripts:  hasScripts,
		Order:       order,
	}, true
}

func (h *CustomMarketplaceHandler) scanMCP() ([]MarketplaceMCPItem, error) {
	mcpDir := filepath.Join(h.resolveRootDir(), "mcp")
	entries, err := os.ReadDir(mcpDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []MarketplaceMCPItem{}, nil
		}
		return nil, err
	}

	items := make([]MarketplaceMCPItem, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		fullPath := filepath.Join(mcpDir, name)
		if entry.IsDir() {
			if !marketplaceSafeIDRe.MatchString(name) {
				continue
			}
			item, ok := readMCPFromFile(name, filepath.Join(fullPath, "mcp.json"), fullPath)
			if ok {
				items = append(items, item)
			}
			continue
		}
		if strings.HasSuffix(strings.ToLower(name), ".json") {
			stem := name[:len(name)-5]
			if !marketplaceSafeIDRe.MatchString(stem) {
				continue
			}
			item, ok := readMCPFromFile(stem, fullPath, mcpDir)
			if ok {
				items = append(items, item)
			}
		}
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].Featured != items[j].Featured {
			return items[i].Featured
		}
		if items[i].Order != items[j].Order {
			return items[i].Order < items[j].Order
		}
		return strings.ToLower(items[i].Title) < strings.ToLower(items[j].Title)
	})

	return items, nil
}

func readMCPFromFile(defaultID, jsonPath, assetDir string) (MarketplaceMCPItem, bool) {
	raw, err := os.ReadFile(jsonPath)
	if err != nil {
		return MarketplaceMCPItem{}, false
	}
	var tpl MarketplaceMCPTemplate
	if err := json.Unmarshal(raw, &tpl); err != nil {
		return MarketplaceMCPItem{}, false
	}
	id := firstNonEmpty(tpl.ID, defaultID)
	name := firstNonEmpty(tpl.Name, tpl.Title, id)
	title := firstNonEmpty(tpl.Title, name)
	transport := firstNonEmpty(tpl.TransportType, "http-streamable")
	order := marketplaceDefaultOrder
	if tpl.Order != nil {
		order = *tpl.Order
	}

	iconDataURL := loadIconDataURL(assetDir, tpl.Icon)

	return MarketplaceMCPItem{
		ID:                id,
		Title:             title,
		Name:              name,
		Description:       strings.TrimSpace(tpl.Description),
		UsageInstructions: strings.TrimSpace(tpl.UsageInstructions),
		Category:          strings.TrimSpace(tpl.Category),
		Tags:              nonNilSlice(tpl.Tags),
		Featured:          tpl.Featured,
		Author:            strings.TrimSpace(tpl.Author),
		IconDataURL:       iconDataURL,
		Order:             order,
		TransportType:     transport,
		URL:               strings.TrimSpace(tpl.URL),
		Headers:           tpl.Headers,
		AuthConfig:        tpl.AuthConfig,
		AdvancedConfig:    tpl.AdvancedConfig,
		StdioConfig:       tpl.StdioConfig,
		EnvVars:           tpl.EnvVars,
		RequiredInputs:    tpl.RequiredInputs,
	}, true
}

func packSkillDirToZip(dirPath string) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	err := filepath.WalkDir(dirPath, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(dirPath, p)
		if err != nil || rel == "." {
			return err
		}
		slashRel := filepath.ToSlash(rel)
		base := d.Name()

		if d.IsDir() {
			if base == "__pycache__" || strings.HasPrefix(base, ".") {
				return filepath.SkipDir
			}
			return nil
		}

		if shouldSkipBundleFile(slashRel, base) {
			return nil
		}

		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		w, err := zw.Create(slashRel)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	})
	if err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func shouldSkipBundleFile(slashRel, base string) bool {
	if strings.HasPrefix(base, ".") || strings.HasSuffix(base, ".pyc") {
		return true
	}
	// Top-level market-only metadata / icon files are excluded from the skill bundle.
	if !strings.Contains(slashRel, "/") {
		lower := strings.ToLower(base)
		if lower == "manifest.json" || strings.HasPrefix(lower, "icon.") {
			return true
		}
	}
	return false
}

func loadIconDataURL(dirPath, explicitIcon string) string {
	candidates := make([]string, 0, 5)
	if explicit := strings.TrimSpace(explicitIcon); explicit != "" && !strings.Contains(explicit, "..") && !strings.ContainsAny(explicit, "/\\") {
		candidates = append(candidates, explicit)
	}
	candidates = append(candidates, "icon.svg", "icon.png", "icon.webp", "icon.jpg")

	for _, name := range candidates {
		mime := iconMimeType(name)
		if mime == "" {
			continue
		}
		full := filepath.Join(dirPath, name)
		st, err := os.Stat(full)
		if err != nil || st.IsDir() || st.Size() <= 0 || st.Size() > marketplaceMaxIconBytes {
			continue
		}
		raw, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw)
	}
	return ""
}

func iconMimeType(filename string) string {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	default:
		return ""
	}
}

// parseSkillFrontmatter extracts name, description, and version from SKILL.md YAML frontmatter.
func parseSkillFrontmatter(content string) (name, description, version string) {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return "", "", ""
	}
	rest := normalized[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", "", ""
	}
	block := rest[:end]
	for _, rawLine := range strings.Split(block, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:colon]))
		val := unquoteYAMLInline(strings.TrimSpace(line[colon+1:]))
		switch key {
		case "name":
			name = val
		case "description":
			description = val
		case "version":
			version = val
		}
	}
	return name, description, version
}

func stripSkillFrontmatter(content string) string {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return strings.TrimSpace(normalized)
	}
	rest := normalized[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return strings.TrimSpace(normalized)
	}
	after := rest[end+4:]
	if strings.HasPrefix(after, "\n") {
		after = after[1:]
	}
	return strings.TrimSpace(after)
}

func listSkillDirBundleFiles(dirPath string) []string {
	files := make([]string, 0, 8)
	_ = filepath.WalkDir(dirPath, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		rel, err := filepath.Rel(dirPath, p)
		if err != nil || rel == "." {
			return nil
		}
		slashRel := filepath.ToSlash(rel)
		base := d.Name()
		if d.IsDir() {
			if base == "__pycache__" || strings.HasPrefix(base, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if shouldSkipBundleFile(slashRel, base) {
			return nil
		}
		files = append(files, slashRel)
		return nil
	})
	sort.Strings(files)
	return files
}

func readSkillDetailFromZip(zipPath string) (string, []string, bool) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", nil, false
	}
	defer func() { _ = zr.Close() }()

	var skillMD string
	files := make([]string, 0, len(zr.File))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		clean := path.Clean(strings.ReplaceAll(f.Name, "\\", "/"))
		files = append(files, clean)
		parts := strings.Split(clean, "/")
		if len(parts) > 0 && parts[len(parts)-1] == "SKILL.md" && len(parts) <= 2 && skillMD == "" {
			if rc, err := f.Open(); err == nil {
				if data, err := io.ReadAll(io.LimitReader(rc, 256<<10)); err == nil {
					skillMD = string(data)
				}
				_ = rc.Close()
			}
		}
	}
	if skillMD == "" {
		return "", nil, false
	}
	sort.Strings(files)
	return skillMD, files, true
}

func unquoteYAMLInline(val string) string {
	if len(val) >= 2 {
		if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
			return val[1 : len(val)-1]
		}
	}
	return val
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func nonNilSlice(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	return in
}
