package skillbridge

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strings"

	"github.com/Tencent/WeKnora/internal/skillbundle"
)

// SanitizeNodeLock accepts npm v2/v3 package locks only. Root descriptions,
// scripts, configs and arbitrary extra JSON never enter the download phase.
// Dependency versions/SRI stay fixed; v2's redundant legacy tree is replaced
// by its equivalent v3 packages representation, which npm 10 understands.
func SanitizeNodeLock(declaration, lock []byte) ([]byte, error) {
	if len(lock) > 8<<20 {
		return nil, fmt.Errorf("Node lock exceeds limit")
	}
	var root, decl map[string]json.RawMessage
	if json.Unmarshal(lock, &root) != nil || json.Unmarshal(declaration, &decl) != nil || root == nil || decl == nil {
		return nil, fmt.Errorf("invalid Node lock or declaration")
	}
	var version int
	if json.Unmarshal(root["lockfileVersion"], &version) != nil || (version != 2 && version != 3) {
		return nil, fmt.Errorf("only npm lockfile v2/v3 is supported")
	}
	var packages map[string]map[string]json.RawMessage
	if json.Unmarshal(root["packages"], &packages) != nil || len(packages) == 0 || len(packages) > 20_000 {
		return nil, fmt.Errorf("invalid Node locked packages")
	}
	lockedRoot, exists := packages[""]
	if !exists {
		return nil, fmt.Errorf("Node lock has no root package")
	}
	cleanRoot := map[string]any{"name": "weknora-private-skill", "version": "1.0.0"}
	for _, key := range []string{"dependencies", "devDependencies", "optionalDependencies", "peerDependencies"} {
		var declared, locked map[string]string
		if data, ok := decl[key]; ok && json.Unmarshal(data, &declared) != nil {
			return nil, fmt.Errorf("invalid declared dependencies")
		}
		if data, ok := lockedRoot[key]; ok && json.Unmarshal(data, &locked) != nil {
			return nil, fmt.Errorf("invalid locked dependencies")
		}
		if len(declared) == 0 && len(locked) == 0 {
			continue
		}
		if !reflect.DeepEqual(declared, locked) {
			return nil, fmt.Errorf("package-lock.json does not match package.json")
		}
		cleanRoot[key] = declared
	}
	cleanPackages := map[string]any{"": cleanRoot}
	for name, pkg := range packages {
		if name == "" {
			continue
		}
		if !strings.HasPrefix(name, "node_modules/") || !skillbundle.SafePath(name) {
			return nil, fmt.Errorf("Node lock contains a local/workspace package")
		}
		var link bool
		if value, ok := pkg["link"]; ok && (json.Unmarshal(value, &link) != nil || link) {
			return nil, fmt.Errorf("Node workspace/local links are not supported")
		}
		clean := map[string]any{}
		for _, key := range []string{"name", "version", "resolved", "integrity"} {
			data, ok := pkg[key]
			if !ok {
				if key == "name" {
					continue
				}
				return nil, fmt.Errorf("incomplete Node lock")
			}
			var text string
			if json.Unmarshal(data, &text) != nil || text == "" || len(text) > 2048 || strings.ContainsAny(text, "\r\n\x00") {
				return nil, fmt.Errorf("invalid Node lock field")
			}
			if key == "resolved" {
				var err error
				text, err = controlledNodeTarball(text)
				if err != nil {
					return nil, err
				}
			}
			if key == "integrity" && !validNodeIntegrity(text) {
				return nil, fmt.Errorf("invalid Node package integrity")
			}
			clean[key] = text
		}
		for _, key := range []string{"dev", "optional", "devOptional", "peer", "hasInstallScript", "inBundle"} {
			if data, ok := pkg[key]; ok {
				var value bool
				if json.Unmarshal(data, &value) != nil {
					return nil, fmt.Errorf("invalid Node lock flag")
				}
				clean[key] = value
			}
		}
		for _, key := range []string{"dependencies", "optionalDependencies", "peerDependencies", "engines"} {
			if data, ok := pkg[key]; ok {
				var value map[string]string
				if json.Unmarshal(data, &value) != nil || len(value) > 512 {
					return nil, fmt.Errorf("invalid Node lock dependency map")
				}
				for k, v := range value {
					if len(k) > 214 || len(v) > 512 || strings.ContainsAny(k+v, "\x00\r\n") {
						return nil, fmt.Errorf("invalid Node dependency field")
					}
				}
				clean[key] = value
			}
		}
		if data, ok := pkg["bin"]; ok {
			var bins map[string]string
			if json.Unmarshal(data, &bins) != nil || len(bins) > 128 {
				return nil, fmt.Errorf("invalid Node executable map")
			}
			for key, target := range bins {
				target = strings.TrimPrefix(target, "./")
				if !skillbundle.SafePath(key) || strings.Contains(key, "/") || !skillbundle.SafePath(target) {
					return nil, fmt.Errorf("unsafe Node executable target")
				}
				bins[key] = target
			}
			clean["bin"] = bins
		}
		for _, key := range []string{"os", "cpu", "libc"} {
			if data, ok := pkg[key]; ok {
				var values []string
				if json.Unmarshal(data, &values) != nil || len(values) > 32 {
					return nil, fmt.Errorf("invalid Node platform constraints")
				}
				for _, value := range values {
					if len(value) > 64 || strings.ContainsAny(value, "\x00\r\n") {
						return nil, fmt.Errorf("invalid Node platform constraint")
					}
				}
				clean[key] = values
			}
		}
		cleanPackages[name] = clean
	}
	return json.Marshal(map[string]any{"name": "weknora-private-skill", "version": "1.0.0", "lockfileVersion": 3, "requires": true, "packages": cleanPackages})
}

func validNodeIntegrity(value string) bool {
	for _, candidate := range strings.Fields(value) {
		algorithm, encoded, ok := strings.Cut(candidate, "-")
		if !ok {
			return false
		}
		size := 0
		switch algorithm {
		case "sha512":
			size = 64
		case "sha384":
			size = 48
		case "sha256":
			size = 32
		case "sha1":
			size = 20
		default:
			return false
		}
		sum, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(sum) != size {
			return false
		}
	}
	return strings.TrimSpace(value) != ""
}

func controlledNodeTarball(raw string) (string, error) {
	if strings.HasPrefix(raw, "https://") {
		local, err := localPackageURL(raw)
		if err != nil {
			return "", err
		}
		raw = local
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Host != "127.0.0.1:8080" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !strings.HasPrefix(u.Path, "/npm/") {
		return "", fmt.Errorf("Node lock selects an unapproved package source")
	}
	_, metadata, err := packageURL(u.RequestURI())
	if err != nil || metadata {
		return "", fmt.Errorf("Node lock must resolve to an approved npm tarball")
	}
	return raw, nil
}
