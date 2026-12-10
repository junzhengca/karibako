package broker

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
)

func exchange(t *testing.T, grant Grant, id, method, target, header, body string) (*http.Response, string) {
	t.Helper()
	server, guest := net.Pipe()
	t.Cleanup(func() { guest.Close() })
	guest.SetDeadline(time.Now().Add(3 * time.Second))
	go Serve(server, map[string]Grant{grant.Name: grant})
	go fmt.Fprintf(guest, "%s\n%s %s HTTP/1.1\r\nHost: untrusted.invalid\r\n%s\r\n%s", id, method, target, header, body)
	resp, err := http.ReadResponse(bufio.NewReader(guest), &http.Request{Method: method})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp, string(raw)
}

func TestDeviceGrantUsesOnlyItsOwnTransport(t *testing.T) {
	var opened atomic.Int32
	grant := Grant{Name: "android", OpenDevice: func() (net.Conn, error) {
		opened.Add(1)
		device, remote := net.Pipe()
		go func() {
			defer remote.Close()
			payload := make([]byte, 3)
			if _, err := io.ReadFull(remote, payload); err == nil {
				_, _ = remote.Write(payload)
			}
		}()
		return device, nil
	}}
	if resp, _ := exchange(t, grant, "other-device", "GET", "/", "", ""); resp.StatusCode != 403 || opened.Load() != 0 {
		t.Fatal("an ungranted name opened the Android device")
	}
	server, guest := net.Pipe()
	defer guest.Close()
	guest.SetDeadline(time.Now().Add(3 * time.Second))
	go Serve(server, map[string]Grant{grant.Name: grant})
	if _, err := io.WriteString(guest, "android\n\x00\xff\x01"); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 3)
	if _, err := io.ReadFull(guest, got); err != nil || string(got) != "\x00\xff\x01" || opened.Load() != 1 {
		t.Fatalf("unexpected device traffic %x, %v", got, err)
	}
}

func TestReadOnlyBazelGrantForwardsOnlyPermittedResource(t *testing.T) {
	digest := strings.Repeat("a3", 32)
	calls := make(chan string, 2)
	cache := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Forwarded-Host") != "" || r.Host == "untrusted.invalid" {
			t.Error("guest-controlled authority or credentials reached upstream")
		}
		calls <- r.Method + " " + r.URL.RequestURI()
		w.Header().Set("Set-Cookie", "hostauth=private")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", "6")
		w.Write([]byte("cached"))
	}))
	defer cache.Close()
	g := Grant{Name: "cache", Kind: "bazel-http", Endpoint: cache.URL + "/shared/"}
	for _, tc := range []struct{ method, bucket, body string }{{"GET", "ac", "cached"}, {"HEAD", "cas", ""}} {
		r, b := exchange(t, g, "cache", tc.method, "/"+tc.bucket+"/"+digest, "Authorization: Bearer guest\r\nCookie: cookie=value\r\nX-Forwarded-Host: bad\r\n", "")
		if r.StatusCode != 200 || b != tc.body || r.ContentLength != 6 || r.Header.Get("Set-Cookie") != "" {
			t.Fatalf("response %v, %q", r, b)
		}
		if want := tc.method + " /shared/" + tc.bucket + "/" + digest; <-calls != want {
			t.Fatalf("upstream should receive %q", want)
		}
	}
}

func TestDeniedCacheRequestsNeverContactUpstream(t *testing.T) {
	var hits atomic.Int32
	cache := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer cache.Close()
	d := "/cas/" + strings.Repeat("b", 64)
	g := Grant{Name: "cache", Kind: "bazel-http", Endpoint: cache.URL}
	for _, tc := range []struct{ id, method, path, header string }{
		{"missing", "GET", d, ""}, {"cache", "PUT", d, ""}, {"cache", "GET", "/cas/../admin", ""},
		{"cache", "GET", d + "?secret=yes", ""}, {"cache", "GET", "http://127.0.0.1" + d, ""},
		{"cache", "GET", d, "Transfer-Encoding: chunked\r\n"}, {"cache", "GET", d, "Upgrade: websocket\r\nConnection: upgrade\r\n"},
		{"cache", "GET", d, "X-Over: " + strings.Repeat("x", 20000) + "\r\n"},
	} {
		r, _ := exchange(t, g, tc.id, tc.method, tc.path, tc.header, "")
		if r.StatusCode < 400 {
			t.Fatalf("allowed %s %s, status %d", tc.method, tc.path, r.StatusCode)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("denied requests contacted host %d times", n)
	}
}

func TestFixedHTTPEndpointRestrictsMethodPathAndRedirect(t *testing.T) {
	var redirected atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1) }))
	defer other.Close()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/submit" {
			t.Fatalf("guest overrode fixed host path %s", r.URL.Path)
		}
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if string(b) == "redirect" {
			http.Redirect(w, r, other.URL, http.StatusFound)
			return
		}
		fmt.Fprint(w, "accepted "+string(b))
	}))
	defer up.Close()
	g := Grant{Name: "worker", Kind: "http", Endpoint: up.URL + "/submit", Methods: []string{"POST"}}
	r, b := exchange(t, g, "worker", "POST", "/", "Content-Length: 3\r\n", "job")
	if r.StatusCode != 200 || b != "accepted job" {
		t.Fatalf("%d %q", r.StatusCode, b)
	}
	r, _ = exchange(t, g, "worker", "GET", "/", "", "")
	if r.StatusCode < 400 {
		t.Fatal("widened method grant")
	}
	r, _ = exchange(t, g, "worker", "POST", "/private", "", "")
	if r.StatusCode < 400 {
		t.Fatal("widened path grant")
	}
	r, _ = exchange(t, g, "worker", "POST", "/", "Content-Length: 8\r\n", "redirect")
	if r.StatusCode < 400 || r.Header.Get("Location") != "" || redirected.Load() != 0 {
		t.Fatal("followed or disclosed upstream redirect")
	}
}

func TestBrokerRejectsOversizedBodies(t *testing.T) {
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Length", "999999999")
	}))
	defer up.Close()
	g := Grant{Name: "fixed", Kind: "http", Endpoint: up.URL, Methods: []string{"GET", "POST"}}
	r, _ := exchange(t, g, "fixed", "POST", "/", "Content-Length: 999999999\r\n", "")
	if r.StatusCode != 413 || hits.Load() != 0 {
		t.Fatalf("request size check: %d (%d upstream hits)", r.StatusCode, hits.Load())
	}
	r, _ = exchange(t, g, "fixed", "GET", "/", "", "")
	if r.StatusCode < 400 {
		t.Fatal("oversized response accepted")
	}
}

func TestExpiredGrantCannotUseHostService(t *testing.T) {
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer up.Close()
	g := Grant{Name: "cache", Kind: "bazel-http", Endpoint: up.URL, ExpiresAt: time.Now().Add(-time.Hour)}
	r, _ := exchange(t, g, "cache", "GET", "/ac/"+strings.Repeat("f", 64), "", "")
	if r.StatusCode != 403 || hits.Load() != 0 {
		t.Fatalf("expired grant status %d, upstream hits %d", r.StatusCode, hits.Load())
	}
}

func TestYamuxIncompleteRequestExpires(t *testing.T) {
	a, b := net.Pipe()
	client, err := yamux.Client(a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := yamux.Server(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	done := make(chan error, 1)
	go func() {
		stream, err := server.AcceptStream()
		if err != nil {
			done <- err
			return
		}
		g := Grant{Name: "short", Kind: "http", Endpoint: "http://127.0.0.1", ExpiresAt: time.Now().Add(100 * time.Millisecond)}
		done <- Serve(stream, map[string]Grant{"short": g})
	}()
	stream, err := client.OpenStream()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if _, err := io.WriteString(stream, "short\nGET "); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("incomplete request succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stalled guest kept the stream alive after grant expiry")
	}
}

func TestRegistryGrantsAllowOnlyReadOnlyCacheResources(t *testing.T) {
	for _, tc := range []struct {
		kind            string
		allowed, denied []string
	}{
		{"go-proxy", []string{"/example.org/pkg/@v/v1.2.3.mod", "/example.org/pkg/@v/list", "/github.com/%21azure/pkg/v2/@v/v2.1.0.zip"}, []string{"/admin", "/example.org/pkg/@v/../admin", "/example.org/pkg/@v/v1.2.3.mod?token=x", "/example.org/pkg/@v/%252e%252e.zip"}},
		{"pypi-cache", []string{"/simple/demo-pkg/", "/packages/a1/b2/demo_pkg-1.0-py3-none-any.whl", "/packages/demo-1.0.tar.gz"}, []string{"/simple/", "/simple/Demo/", "/packages/%2e%2e/admin.zip", "/packages/demo/setup.py"}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			var hits atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if !strings.HasPrefix(r.URL.Path, "/cache/") || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
					t.Errorf("guest authority or credentials reached upstream: %s %v", r.URL, r.Header)
				}
				if r.Method != "GET" && r.Method != "HEAD" {
					t.Errorf("upstream write: %s", r.Method)
				}
				fmt.Fprint(w, "cached")
			}))
			defer up.Close()
			g := Grant{Name: "registry", Kind: tc.kind, Endpoint: up.URL + "/cache/"}
			for _, p := range tc.allowed {
				r, body := exchange(t, g, g.Name, "GET", p, "Authorization: Bearer guest\r\nCookie: secret=x\r\n", "")
				if r.StatusCode != 200 || body != "cached" {
					t.Fatalf("GET %s: %s %q", p, r.Status, body)
				}
			}
			for _, p := range append(tc.denied, "http://elsewhere.invalid"+tc.allowed[0]) {
				r, _ := exchange(t, g, g.Name, "GET", p, "", "")
				if r.StatusCode != 403 {
					t.Fatalf("GET %s: %s", p, r.Status)
				}
			}
			r, _ := exchange(t, g, g.Name, "POST", tc.allowed[0], "Content-Length: 0\r\n", "")
			if r.StatusCode != 403 || int(hits.Load()) != len(tc.allowed) {
				t.Fatalf("writes and denied paths must stay in the sandbox, %s/%d hits", r.Status, hits.Load())
			}
			g.Methods = []string{"POST"}
			if g.Validate() == nil {
				t.Fatal("registry allowed an explicit write grant")
			}
		})
	}
}

func TestExpiredGrantCannotOpenDevice(t *testing.T) {
	var opened atomic.Int32
	g := Grant{Name: "device", ExpiresAt: time.Now().Add(-time.Minute), OpenDevice: func() (net.Conn, error) {
		opened.Add(1)
		return nil, errors.New("unexpected device lookup")
	}}
	r, _ := exchange(t, g, "device", "GET", "/", "", "")
	if r.StatusCode != 403 || opened.Load() != 0 {
		t.Fatalf("expired device status %d, opens %d", r.StatusCode, opened.Load())
	}
}

func TestSaturatedBrokerRepliesRetryableBusy(t *testing.T) {
	for range cap(slots) {
		slots <- struct{}{}
	}
	t.Cleanup(func() {
		for range cap(slots) {
			<-slots
		}
	})
	g := Grant{Name: "fixed", Kind: "http", Endpoint: "http://127.0.0.1"}
	server, guest := net.Pipe()
	defer guest.Close()
	guest.SetDeadline(time.Now().Add(3 * time.Second))
	seen := make(chan Observation, 1)
	go ServeObserved(server, func(string) (Grant, bool) { return g, true }, func(o Observation) { seen <- o })
	go io.WriteString(guest, "fixed\nGET / HTTP/1.1\r\nHost: x\r\n\r\n")
	raw, _ := io.ReadAll(guest)
	want := "HTTP/1.1 503 Service Unavailable\r\nConnection: close\r\nX-Karibako-Result: broker-busy\r\nRetry-After: 1\r\nContent-Length: 0\r\n\r\n"
	if string(raw) != want {
		t.Fatalf("busy reply = %q", raw)
	}
	if o := <-seen; !o.Busy || o.Denied {
		t.Fatalf("busy rejection was not counted separately: %+v", o)
	}
}
