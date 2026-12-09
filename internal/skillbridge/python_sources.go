package skillbridge

import _ "embed"

// PythonSourceHelper is platform code, not copied from a market package. Its
// plan mode reads static metadata only; build mode must run WITHOUT a bridge
// in a separate offline container containing dependency sources, not skills.
//
//go:embed python_sources.py
var PythonSourceHelper []byte

type PythonSourceLock struct {
	Name          string   `json:"name"`
	Version       string   `json:"version"`
	SHA256        string   `json:"sha256"`
	BuildRequires []string `json:"build_requires"`
}

type PythonSourcePlan struct {
	Format  int                `json:"format"`
	Sources []PythonSourceLock `json:"sources"`
}
