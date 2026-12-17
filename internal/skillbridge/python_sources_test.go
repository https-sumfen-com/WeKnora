package skillbridge

import (
	"os/exec"
	"testing"
)

func TestPythonSourceStaticParserBoundaries(t *testing.T) {
	python := ""
	for _, name := range []string{"python3", "python"} {
		candidate, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		check := exec.Command(candidate, "-I", "-c", "import sys,tomllib; from pip._vendor.packaging.utils import parse_sdist_filename; assert sys.version_info >= (3,12)")
		if check.Run() == nil {
			python = candidate
			break
		}
	}
	if python == "" {
		t.Skip("requires Python 3.12+ and pip vendored packaging")
	}
	if output, err := exec.Command(python, "-I", "-B", "python_sources_test.py").CombinedOutput(); err != nil {
		t.Fatalf("static source parser: %v\n%s", err, output)
	}
}
