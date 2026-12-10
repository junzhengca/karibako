package broker

import (
	"bufio"
	"bytes"
	"net/http"
	"net/url"
	"path"
	"strings"
	"testing"
)

// Real request targets from the broker tests, accepted and rejected.
var fuzzTargets = []string{
	"/", "/submit", "/ac/" + strings.Repeat("f", 64), "/cas/" + strings.Repeat("b", 64), "/cas/../admin",
	"/example.org/pkg/@v/v1.2.3.mod", "/example.org/pkg/@v/list", "/github.com/%21azure/pkg/v2/@v/v2.1.0.zip",
	"/admin", "/example.org/pkg/@v/../admin", "/example.org/pkg/@v/v1.2.3.mod?token=x", "/example.org/pkg/@v/%252e%252e.zip",
	"/simple/demo-pkg/", "/packages/a1/b2/demo_pkg-1.0-py3-none-any.whl", "/packages/demo-1.0.tar.gz",
	"/simple/", "/simple/Demo/", "/packages/%2e%2e/admin.zip", "/packages/demo/setup.py", "http://other.invalid/x", "*",
}

var fuzzGrants = []Grant{
	{Name: "worker", Kind: "http", Endpoint: "http://upstream.invalid/submit", Methods: []string{"GET", "HEAD", "POST"}},
	{Name: "cache", Kind: "bazel-http", Endpoint: "http://upstream.invalid/shared/"},
	{Name: "goproxy", Kind: "go-proxy", Endpoint: "http://upstream.invalid/cache/"},
	{Name: "pypi", Kind: "pypi-cache", Endpoint: "http://upstream.invalid/cache"},
}

// checkTarget asserts that an admitted request never leaves the granted endpoint.
func checkTarget(t *testing.T, g Grant, target string) {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil || u.Host != "upstream.invalid" || u.RawQuery != "" || u.Fragment != "" || u.User != nil ||
		!strings.HasPrefix(target, strings.TrimRight(g.Endpoint, "/")) || len(target) > len(g.Endpoint)+3*4096 {
		t.Fatalf("%s grant admitted target %q (err %v)", g.Kind, target, err)
	}
	if p := strings.TrimSuffix(u.Path, "/"); path.Clean(p) != p {
		t.Fatalf("%s grant admitted non-canonical path %q", g.Kind, target)
	}
}

func FuzzReadRequest(f *testing.F) {
	for _, g := range fuzzGrants {
		if err := g.Validate(); err != nil {
			f.Fatal(err)
		}
	}
	for _, target := range fuzzTargets {
		f.Add([]byte("GET " + target + " HTTP/1.1\r\nHost: untrusted.invalid\r\nAuthorization: Bearer guest\r\n\r\n"))
	}
	f.Add([]byte("POST / HTTP/1.1\r\nHost: untrusted.invalid\r\nContent-Length: 3\r\n\r\njob"))
	f.Add([]byte("POST / HTTP/1.1\r\nHost: untrusted.invalid\r\nContent-Length: 999999999\r\n\r\n"))
	f.Add([]byte("POST / HTTP/1.1\r\nHost: untrusted.invalid\r\nTransfer-Encoding: chunked\r\n\r\n3\r\njob\r\n0\r\n\r\n"))
	f.Add([]byte("GET / HTTP/1.1\r\nHost: untrusted.invalid\r\nX-Long: " + strings.Repeat("a", headerLimit) + "\r\n\r\n"))
	// Many short header lines that together pass the limit; the mutator rarely grows inputs this large.
	f.Add([]byte("GET / HTTP/1.1\r\nHost: untrusted.invalid\r\n" + strings.Repeat("X-Many: aaaaaaaa\r\n", 3*headerLimit/18) + "\r\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		src := bytes.NewReader(data)
		req, err := readRequest(bufio.NewReaderSize(src, headerLimit))
		// Headers are capped at headerLimit; the reader may also buffer one more window.
		if read := len(data) - src.Len(); read > 2*headerLimit {
			t.Fatalf("read %d bytes while parsing headers", read)
		}
		if err != nil {
			return
		}
		if req.ContentLength < 0 || len(req.TransferEncoding) > 0 || req.Proto != "HTTP/1.1" || req.Host == "" {
			t.Fatalf("accepted unsupported framing: %+v", req)
		}
		for _, g := range fuzzGrants {
			if target, ok := g.target(req); ok {
				checkTarget(t, g, target)
			}
		}
	})
}

func FuzzRegistryPath(f *testing.F) {
	for _, target := range fuzzTargets {
		f.Add(target)
	}
	f.Fuzz(func(t *testing.T, target string) {
		req, err := http.ReadRequest(bufio.NewReader(strings.NewReader("GET " + target + " HTTP/1.1\r\nHost: untrusted.invalid\r\n\r\n")))
		if err != nil {
			return
		}
		for _, kind := range []string{"go-proxy", "pypi-cache", "http"} {
			resource, ok := registryPath(kind, req)
			if !ok {
				continue
			}
			if kind == "http" {
				t.Fatalf("registryPath accepted a non-registry kind for %q", target)
			}
			u, err := url.Parse("http://upstream.invalid" + resource)
			if err != nil || u.Host != "upstream.invalid" || u.RawQuery != "" || u.Fragment != "" || u.Path != req.URL.Path ||
				len(resource) > 3*4096 || !strings.HasPrefix(resource, "/") || strings.Contains(u.Path, "/../") || strings.HasSuffix(u.Path, "/..") {
				t.Fatalf("%s accepted %q as %q (err %v)", kind, target, resource, err)
			}
		}
	})
}
