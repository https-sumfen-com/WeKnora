package skillbundle

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Policy is platform configuration, never part of a marketplace install body.
// Loading it has no filesystem, Docker, queue or network side effects.
type Policy struct {
	InstallEnabled  bool
	BuildEnabled    bool
	RuntimeEnabled  bool
	InstallAccounts []string // Empty means all Web accounts; configured by server only.
	StoreDirectory  string
	BaseImage       string
	BuildTimeout    time.Duration
	StoreLimits     StoreLimits
}

var pinnedImage = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]*@sha256:[a-f0-9]{64}$`)
var accountUUID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func (p Policy) AllowsInstall(owner string) bool {
	if owner == "" || !p.InstallEnabled || !p.BuildEnabled || !p.RuntimeEnabled {
		return false
	}
	if len(p.InstallAccounts) == 0 {
		return true
	}
	for _, allowed := range p.InstallAccounts {
		if owner == allowed {
			return true
		}
	}
	return false
}

func IsPinnedImage(image string) bool { return pinnedImage.MatchString(image) }

func LoadPolicy(read func(string) string) (Policy, error) {
	p := Policy{BuildTimeout: 15 * time.Minute, StoreLimits: StoreLimits{
		ObjectBytes: 512 << 20, AccountBytes: 2 << 30, TotalBytes: 8 << 30,
	}}
	for _, flag := range []struct {
		name string
		dst  *bool
	}{{"INSTALL", &p.InstallEnabled}, {"BUILD", &p.BuildEnabled}, {"RUNTIME", &p.RuntimeEnabled}} {
		name := "WEKNORA_PERSONAL_SKILL_" + flag.name + "_ENABLED"
		value := strings.TrimSpace(read(name))
		if value == "" {
			continue
		}
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return p, fmt.Errorf("invalid %s boolean", name)
		}
		*flag.dst = parsed
	}
	p.StoreDirectory = strings.TrimSpace(read("WEKNORA_PERSONAL_SKILL_STORE_DIR"))
	p.BaseImage = strings.TrimSpace(read("WEKNORA_PERSONAL_SKILL_BASE_IMAGE"))
	if raw := strings.TrimSpace(read("WEKNORA_PERSONAL_SKILL_INSTALL_ACCOUNTS")); raw != "" {
		for _, id := range strings.Split(raw, ",") {
			id = strings.TrimSpace(id)
			if !accountUUID.MatchString(id) || len(p.InstallAccounts) >= 100 {
				return p, fmt.Errorf("invalid personal skill installation account allowlist")
			}
			p.InstallAccounts = append(p.InstallAccounts, id)
		}
	}
	if !p.InstallEnabled && !p.BuildEnabled && !p.RuntimeEnabled {
		return p, nil
	}
	if !privateDirectory(p.StoreDirectory) || !pinnedImage.MatchString(p.BaseImage) {
		return p, fmt.Errorf("personal skills require a private absolute store directory and digest-pinned base image")
	}
	if (p.InstallEnabled || p.BuildEnabled) && !p.RuntimeEnabled {
		return p, fmt.Errorf("personal skill installation/build requires runtime support")
	}
	if p.InstallEnabled && !p.BuildEnabled {
		return p, fmt.Errorf("personal skill installation requires the dedicated builder")
	}
	return p, nil
}

func privateDirectory(directory string) bool {
	if !filepath.IsAbs(directory) {
		return false
	}
	clean := filepath.Clean(directory)
	return clean != string(filepath.Separator) && clean != filepath.VolumeName(clean)+string(filepath.Separator)
}
