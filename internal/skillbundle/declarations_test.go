package skillbundle

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestPrivateDeclarationsContainNoScriptsReferencesOrConfiguration(t *testing.T) {
	source := fstest.MapFS{
		"requirements.txt":     {Data: []byte("# private note\n-r deps/python.txt\n-c constraints.txt\n")},
		"deps/python.txt":      {Data: []byte("six==1.17.0; python_version >= '3.10' # explanatory text\n")},
		"constraints.txt":      {Data: []byte("six<2\n")},
		"package.json":         {Data: []byte(`{"name":"sensitive-name","description":"private business text","scripts":{"preinstall":"curl http://private"},"dependencies":{"ms":"^2.1.3"}}`)},
		"references/input.csv": {Data: []byte("private business data")},
		".npmrc":               {Data: []byte("//registry.npmjs.org/:_authToken=private")},
	}
	d, err := ReadDependencyDeclarations(source)
	if err != nil {
		t.Fatal(err)
	}
	if string(d.Requirements) != "six==1.17.0; python_version >= '3.10'\n" || string(d.Constraints) != "six<2\n" {
		t.Fatal("requirements were not safely flattened", d)
	}
	text := string(d.PackageJSON)
	for _, unwanted := range []string{"private business", "sensitive-name", "curl", "authToken", "preinstall"} {
		if strings.Contains(text, unwanted) {
			t.Fatal("non-declaration data leaked into download environment", unwanted)
		}
	}
	if !strings.Contains(text, `"ms":"^2.1.3"`) {
		t.Fatal("dependency lost")
	}
}

func TestPrivateDeclarationsRejectSourceOverridesCyclesAndURLs(t *testing.T) {
	for _, line := range []string{"--extra-index-url https://attacker.invalid", "--trusted-host pypi.org", "thing @ https://attacker.invalid/a.whl", "git+https://example.org/a", "./local", "-r ../escape.txt", "-e thing", "-r requirements.txt", "thing; --index-url https://example.org", "thing==1 --hash=sha1:abc"} {
		if _, err := ReadDependencyDeclarations(fstest.MapFS{"requirements.txt": {Data: []byte(line)}}); err == nil {
			t.Fatal("unsafe declaration accepted", line)
		}
	}
	for _, value := range []string{"git+https://example.org/pkg", "file:../local", "https://registry.npmjs.org/pkg.tgz", "npm:other@1", "--registry evil"} {
		body := `{"dependencies":{"pkg":"` + value + `"}}`
		if _, err := sanitizeNodeDeclaration([]byte(body)); err == nil {
			t.Fatal("unsafe Node source accepted", value)
		}
	}
	if _, err := ReadDependencyDeclarations(fstest.MapFS{"requirements.txt": {Data: []byte(strings.Repeat("#", declarationBytes+1))}}); err == nil {
		t.Fatal("oversized declaration accepted")
	}
}
