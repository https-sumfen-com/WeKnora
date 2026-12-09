package skillbridge

import (
	"bytes"
	"strings"
	"testing"
)

func TestPrivateNodeLockPreservesExactPackagesButDropsSourceOnlyData(t *testing.T) {
	declaration := []byte(`{"name":"weknora-private-skill","dependencies":{"ms":"2.1.3"}}`)
	integrity := "sha512-" + strings.Repeat("A", 86) + "=="
	lock := []byte(`{"lockfileVersion":2,"privateNote":"business input","packages":{"":{"name":"private-name","scripts":{"install":"untrusted"},"dependencies":{"ms":"2.1.3"}},"node_modules/ms":{"version":"2.1.3","resolved":"https://registry.npmjs.org/ms/-/ms-2.1.3.tgz","integrity":"` + integrity + `","license":"private note"}}}`)
	clean, err := SanitizeNodeLock(declaration, lock)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(clean, []byte(localBase+"/npm/ms/-/ms-2.1.3.tgz")) || !bytes.Contains(clean, []byte(`"lockfileVersion":3`)) {
		t.Fatal(string(clean))
	}
	for _, secret := range []string{"business input", "private-name", "untrusted", "private note"} {
		if bytes.Contains(clean, []byte(secret)) {
			t.Fatal("non-declaration data entered lock", secret)
		}
	}
	if _, err := SanitizeNodeLock(declaration, clean); err != nil {
		t.Fatal("normalized lock not reusable", err)
	}
	bad := bytes.ReplaceAll(lock, []byte("https://registry.npmjs.org/ms/-/ms-2.1.3.tgz"), []byte("https://127.0.0.1/private.tgz"))
	if _, err := SanitizeNodeLock(declaration, bad); err == nil {
		t.Fatal("private Node source accepted")
	}
	if _, err := SanitizeNodeLock([]byte(`{"dependencies":{"ms":"3"}}`), lock); err == nil {
		t.Fatal("lock/declaration mismatch accepted")
	}
}
