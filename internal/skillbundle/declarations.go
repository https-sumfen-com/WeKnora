package skillbundle

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strings"
)

// DependencyDeclarations is the ONLY source-derived data allowed into the
// download container. Documentation, scripts, references and input data stay
// outside it. All paths here are generated names, not user-selected targets.
type DependencyDeclarations struct {
	Requirements []byte
	Constraints  []byte
	PackageJSON  []byte
}

const declarationBytes = 256 << 10

var requirementLine = regexp.MustCompile(`(?i)^[a-z0-9][a-z0-9._-]*(?:\[[a-z0-9_,.-]+\])?\s*(?:\(?\s*(?:===|==|~=|!=|<=|>=|<|>)\s*[a-z0-9.*+!_-]+(?:\s*,\s*(?:===|==|~=|!=|<=|>=|<|>)\s*[a-z0-9.*+!_-]+)*\s*\)?)?(?:\s*;\s*[a-z0-9_ .<>=!()"'-]+)?$`)
var requirementHash = regexp.MustCompile(`^--hash=sha256:[a-fA-F0-9]{64}$`)
var dependencyName = regexp.MustCompile(`^(?:@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*$`)
var dependencyRange = regexp.MustCompile(`^[a-zA-Z0-9*^~<>=|. +_-]{1,160}$`)

// ReadDependencyDeclarations accepts a confined source FS (e.g. the validated
// immutable ZIP), not an arbitrary host directory. It never executes a parser
// or package manager, and never forwards user config files to the downloader.
func ReadDependencyDeclarations(source fs.FS) (*DependencyDeclarations, error) {
	d := &DependencyDeclarations{}
	visited := make(map[string]bool)
	visiting := make(map[string]bool)
	var requirementLines, constraintLines []string
	var total int
	var readRequirements func(string, bool, int) error
	readRequirements = func(name string, constraints bool, depth int) error {
		key := fmt.Sprintf("%t:%s", constraints, name)
		if depth > 8 || !SafePath(name) || visiting[name] {
			return fmt.Errorf("unsafe or cyclic requirements reference")
		}
		if visited[key] {
			return nil
		}
		if len(visited) >= 32 {
			return fmt.Errorf("too many dependency declaration files")
		}
		body, err := readDeclaration(source, name)
		if err != nil {
			return err
		}
		total += len(body)
		if total > 1<<20 {
			return fmt.Errorf("dependency declarations exceed limit")
		}
		visited[key], visiting[name] = true, true
		defer delete(visiting, name)
		// Standard requirements continuation only; arbitrary backslashes and
		// URLs are rejected by the complete line grammar below.
		text := strings.ReplaceAll(strings.ReplaceAll(string(body), "\r\n", "\n"), "\\\n", " ")
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			line, _, _ = strings.Cut(line, " #")
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "-") {
				parts := strings.Fields(line)
				if len(parts) != 2 || (parts[0] != "-r" && parts[0] != "--requirement" && parts[0] != "-c" && parts[0] != "--constraint") || strings.ContainsAny(parts[1], "\\:") || path.IsAbs(parts[1]) {
					return fmt.Errorf("unsupported requirements option; only confined -r/-c references are allowed")
				}
				target := path.Join(path.Dir(name), parts[1])
				if !SafePath(target) {
					return fmt.Errorf("requirements reference escapes the skill")
				}
				isConstraint := constraints || parts[0] == "-c" || parts[0] == "--constraint"
				if err := readRequirements(target, isConstraint, depth+1); err != nil {
					return err
				}
				continue
			}
			pieces := strings.Split(line, " --hash=")
			if !requirementLine.MatchString(strings.TrimSpace(pieces[0])) {
				return fmt.Errorf("unsupported requirement; URLs, VCS, local packages and source overrides are not allowed")
			}
			for _, hash := range pieces[1:] {
				if !requirementHash.MatchString("--hash=" + strings.TrimSpace(hash)) {
					return fmt.Errorf("invalid requirement file hash")
				}
			}
			if constraints {
				constraintLines = append(constraintLines, line)
			} else {
				requirementLines = append(requirementLines, line)
			}
		}
		return nil
	}
	if _, err := fs.Stat(source, "requirements.txt"); err == nil {
		if err := readRequirements("requirements.txt", false, 0); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if len(requirementLines) > 0 {
		d.Requirements = []byte(strings.Join(requirementLines, "\n") + "\n")
	}
	if len(constraintLines) > 0 {
		d.Constraints = []byte(strings.Join(constraintLines, "\n") + "\n")
	}
	packageBody, err := readDeclaration(source, "package.json")
	if errors.Is(err, fs.ErrNotExist) {
		return d, nil
	}
	if err != nil {
		return nil, err
	}
	d.PackageJSON, err = sanitizeNodeDeclaration(packageBody)
	return d, err
}

func readDeclaration(source fs.FS, name string) ([]byte, error) {
	if source == nil || !SafePath(name) {
		return nil, fmt.Errorf("invalid dependency declaration path")
	}
	f, err := source.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > declarationBytes {
		return nil, fmt.Errorf("dependency declaration is not a bounded regular file")
	}
	body, err := io.ReadAll(io.LimitReader(f, declarationBytes+1))
	if err != nil || len(body) > declarationBytes {
		return nil, fmt.Errorf("dependency declaration exceeds limit")
	}
	return body, nil
}

func sanitizeNodeDeclaration(body []byte) ([]byte, error) {
	var raw map[string]json.RawMessage
	if json.Unmarshal(body, &raw) != nil || raw == nil {
		return nil, fmt.Errorf("invalid package.json")
	}
	for _, forbidden := range []string{"workspaces", "overrides", "resolutions", "bundledDependencies", "bundleDependencies"} {
		if _, exists := raw[forbidden]; exists {
			return nil, fmt.Errorf("unsupported package.json dependency mechanism: %s", forbidden)
		}
	}
	clean := map[string]any{"name": "weknora-private-skill", "version": "1.0.0", "private": true}
	count := 0
	for _, key := range []string{"dependencies", "devDependencies", "optionalDependencies", "peerDependencies"} {
		data, exists := raw[key]
		if !exists {
			continue
		}
		var dependencies map[string]string
		if json.Unmarshal(data, &dependencies) != nil || dependencies == nil {
			return nil, fmt.Errorf("invalid Node dependency declarations")
		}
		for name, value := range dependencies {
			count++
			if count > 512 || len(name) > 214 || !dependencyName.MatchString(name) || !dependencyRange.MatchString(value) || strings.Contains(value, "--") || strings.TrimSpace(value) == "" {
				return nil, fmt.Errorf("unsupported Node dependency; only controlled registry names/ranges are allowed")
			}
		}
		clean[key] = dependencies
	}
	return json.Marshal(clean)
}
