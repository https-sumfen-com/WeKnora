package skillbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDependencyRoutesCannotSelectAnOutboundHost(t *testing.T) {
	for _, route := range []string{"https://127.0.0.1/", "//169.254.169.254/latest/meta-data", "/pypi/files/packages/../../private", "/npm/pkg?registry=http://127.0.0.1", "/npm/-/audit", "/arbitrary/https://example.com", `/npm/a\b`, "/pypi/simple/a%2fb/"} {
		if _, _, err := packageURL(route); err == nil {
			t.Fatal("unapproved route accepted", route)
		}
	}
	for _, route := range []string{"/pypi/simple/six/", "/pypi/files/packages/aa/bb/six.whl", "/npm/lodash", "/npm/@scope%2fpkg", "/npm/@scope/pkg/-/pkg-1.0.0.tgz"} {
		u, _, err := packageURL(route)
		if err != nil || u.Scheme != "https" || !permittedHost(u.Host) {
			t.Fatal(route, u, err)
		}
	}
	for _, address := range []string{"127.0.0.1", "10.0.0.1", "172.16.1.132", "169.254.169.254", "100.100.100.200", "198.18.0.1", "::1", "fc00::1", "fe80::1", "::ffff:172.16.1.122", "64:ff9b::a00:1", "2002:ac10:17a::1"} {
		if publicAddress(netip.MustParseAddr(address)) {
			t.Fatal("private/special address accepted", address)
		}
	}
	if !publicAddress(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("public address rejected")
	}
	for _, address := range []string{"fec0::1", "::7f00:1", "100::1"} {
		if publicAddress(netip.MustParseAddr(address)) {
			t.Fatal("special IPv6 destination accepted", address)
		}
	}
}

func TestDependencyMetadataRewritesOnlyApprovedFileSources(t *testing.T) {
	python := []byte(`{"meta":{"api-version":"1.0"},"files":[{"filename":"six.whl","url":"https://files.pythonhosted.org/packages/aa/six.whl","hashes":{"sha256":"abc"}}]}`)
	data, err := rewriteMetadata("pypi.org", python)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(localBase+"/pypi/files/packages/aa/six.whl")) {
		t.Fatal(string(data))
	}
	node := []byte(`{"name":"pkg","versions":{"1.0":{"dist":{"tarball":"https://registry.npmjs.org/pkg/-/pkg-1.tgz","integrity":"sha512-abc"}}}}`)
	data, err = rewriteMetadata("registry.npmjs.org", node)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(localBase+"/npm/pkg/-/pkg-1.tgz")) || !bytes.Contains(data, []byte("sha512-abc")) {
		t.Fatal(string(data))
	}
	for _, raw := range []string{"http://registry.npmjs.org/pkg.tgz", "https://127.0.0.1/pkg", "https://user:secret@registry.npmjs.org/pkg/-/pkg.tgz", "https://registry.npmjs.org:444/pkg/-/pkg.tgz", "https://files.pythonhosted.org/private"} {
		if _, err := localPackageURL(raw); err == nil {
			t.Fatal("unapproved metadata URL accepted", raw)
		}
	}
}

func TestDependencyPythonSimpleMediaTypeRemainsCompatibleWithPip(t *testing.T) {
	fetcher := NewPackageFetcher()
	fetcher.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Accept") != "application/vnd.pypi.simple.v1+json" {
			t.Fatal("missing PyPI Simple content negotiation")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"meta":{"api-version":"1.0"},"files":[]}`))}, nil
	})
	response, err := fetcher.Fetch(context.Background(), Request{Method: "GET", Path: "/pypi/simple/six/"})
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.Header.Get("Content-Type") != "application/vnd.pypi.simple.v1+json" {
		t.Fatal("rewritten metadata must retain pip's required media type")
	}
}

func TestDependencyBridgeCarriesDownloadsButNoBrowserCredentials(t *testing.T) {
	fetcher := NewPackageFetcher()
	fetcher.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "registry.npmjs.org" || r.Method != "GET" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Fatal("unexpected outbound request", r.URL.Host)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/octet-stream"}}, Body: io.NopCloser(strings.NewReader("package bytes"))}, nil
	})
	controllerInput, helperOutput := io.Pipe()
	helperInput, controllerOutput := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		controllerInput.Close()
		helperOutput.Close()
		helperInput.Close()
		controllerOutput.Close()
	})
	ready := make(chan struct{})
	go func() { _ = Controller(ctx, controllerInput, controllerOutput, fetcher, ready) }()
	proxy := NewProxy(helperInput, helperOutput)
	if err := proxy.Ready(); err != nil {
		t.Fatal(err)
	}
	<-ready
	server := httptest.NewServer(proxy)
	defer server.Close()
	req, err := http.NewRequest("GET", server.URL+"/npm/pkg/-/pkg-1.tgz", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer must-not-forward")
	req.Header.Set("Cookie", "private-session")
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != 200 || string(body) != "package bytes" {
		t.Fatal(response.StatusCode, string(body), err)
	}
	if !strings.Contains(response.Header.Get("Cache-Control"), "max-age=") || strings.Contains(response.Header.Get("Cache-Control"), "no-store") {
		t.Fatal("package downloads must remain cacheable for the offline install stage")
	}
	blocked, err := server.Client().Post(server.URL+"/npm/pkg", "application/json", strings.NewReader(`{"private":"data"}`))
	if err != nil {
		t.Fatal(err)
	}
	blocked.Body.Close()
	if blocked.StatusCode != 405 {
		t.Fatal("upload was not rejected")
	}
}

func TestDependencyBudgetAndInvalidProtocolFailClosed(t *testing.T) {
	fetcher := NewPackageFetcher()
	fetcher.remaining = 4
	fetcher.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("too large"))}, nil
	})
	response, err := fetcher.Fetch(context.Background(), Request{Method: "GET", Path: "/npm/pkg/-/pkg.tgz"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(response.Body)
	response.Body.Close()
	if err == nil {
		t.Fatal("cumulative quota not enforced")
	}
	var out bytes.Buffer
	if err := Controller(context.Background(), strings.NewReader(`{"method":"CONNECT","path":"/npm/pkg"}`+"\n"), &out, fetcher, nil); err == nil {
		t.Fatal("missing handshake accepted")
	}
	line, _ := json.Marshal(Request{Ready: true})
	protocol := string(line) + "\n" + `{"method":"POST","path":"/npm/pkg"}` + "\n"
	if err := Controller(context.Background(), strings.NewReader(protocol), &out, fetcher, nil); err == nil {
		t.Fatal("unsupported method accepted")
	}
}
