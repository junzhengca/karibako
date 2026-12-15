package dashboard

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testAuth(t *testing.T, bound string) (*Auth, http.Handler) {
	t.Helper()
	addr, err := net.ResolveTCPAddr("tcp", bound)
	if err != nil {
		t.Fatal(err)
	}
	a := NewAuth(addr)
	return a, a.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
}

func serve(h http.Handler, method, url, host string, headers map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, url, nil)
	r.Host = host
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func signIn(t *testing.T, a *Auth, h http.Handler, host string) *http.Cookie {
	t.Helper()
	w := serve(h, "GET", SignInPath+"?code="+a.code, host, nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("sign-in = %d %v", w.Code, w.Header())
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].Value != a.session {
		t.Fatalf("sign-in cookie %+v", cookies)
	}
	return cookies[0]
}

func TestLaunchCodeSignsInOnce(t *testing.T) {
	a, h := testAuth(t, "127.0.0.1:8080")
	if got := a.LaunchURL(); got != "http://127.0.0.1:8080/session?code="+a.code || a.code == "" || a.code == a.session {
		t.Fatalf("launch URL %q", got)
	}
	host := "127.0.0.1:8080"
	if w := serve(h, "GET", SignInPath+"?code=wrong", host, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong code = %d", w.Code)
	}
	signIn(t, a, h, host)
	if w := serve(h, "GET", SignInPath+"?code="+a.code, host, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("reused code = %d", w.Code)
	}
}

func TestRequestsWithoutSessionGet401(t *testing.T) {
	a, h := testAuth(t, "127.0.0.1:8080")
	host := "127.0.0.1:8080"
	good := signIn(t, a, h, host)
	bad := &http.Cookie{Name: good.Name, Value: "forged"}
	websocket := map[string]string{"Connection": "Upgrade", "Upgrade": "websocket", "Origin": "http://" + host}
	for _, path := range []string{"/", "/app.js", "/api/v1/version", "/api/v1/events"} {
		if w := serve(h, "GET", path, host, nil); w.Code != http.StatusUnauthorized {
			t.Errorf("GET %s without cookie = %d", path, w.Code)
		}
		if w := serve(h, "GET", path, host, nil, bad); w.Code != http.StatusUnauthorized {
			t.Errorf("GET %s with forged cookie = %d", path, w.Code)
		}
		if w := serve(h, "GET", path, host, websocket); w.Code != http.StatusUnauthorized {
			t.Errorf("WebSocket %s without cookie = %d", path, w.Code)
		}
		if w := serve(h, "GET", path, host, nil, good); w.Code != http.StatusOK {
			t.Errorf("GET %s with session = %d", path, w.Code)
		}
	}
}

func TestForeignHostGets403(t *testing.T) {
	a, h := testAuth(t, "127.0.0.1:8080")
	good := signIn(t, a, h, "127.0.0.1:8080")
	for _, host := range []string{"attacker.example:8080", "localhost:8080", "127.0.0.1:9090", "127.0.0.1", ""} {
		if w := serve(h, "GET", "/api/v1/version", host, nil, good); w.Code != http.StatusForbidden {
			t.Errorf("Host %q = %d", host, w.Code)
		}
	}
	if w := serve(h, "GET", SignInPath+"?code="+a.code, "attacker.example:8080", nil); w.Code != http.StatusForbidden {
		t.Errorf("rebound sign-in = %d", w.Code)
	}
}

func TestWildcardBindAcceptsOnlyIPLiterals(t *testing.T) {
	_, h := testAuth(t, "0.0.0.0:8080")
	for host, want := range map[string]int{"192.0.2.7:8080": http.StatusUnauthorized, "[::1]:8080": http.StatusUnauthorized, "attacker.example:8080": http.StatusForbidden, "192.0.2.7:9090": http.StatusForbidden} {
		if w := serve(h, "GET", "/", host, nil); w.Code != want {
			t.Errorf("Host %q = %d, want %d", host, w.Code, want)
		}
	}
}

func TestForgedCrossSitePostIsRejected(t *testing.T) {
	a, h := testAuth(t, "127.0.0.1:8080")
	host := "127.0.0.1:8080"
	good := signIn(t, a, h, host)
	for name, headers := range map[string]map[string]string{
		"foreign origin":  {"Origin": "http://attacker.example"},
		"other port":      {"Origin": "http://127.0.0.1:9090"},
		"opaque origin":   {"Origin": "null"},
		"no origin":       nil,
		"foreign upgrade": {"Origin": "http://attacker.example", "Upgrade": "websocket"},
	} {
		method := "POST"
		if headers["Upgrade"] != "" {
			method = "GET"
		}
		if w := serve(h, method, "/api/v1/sandboxes/box/destroy", host, headers, good); w.Code != http.StatusForbidden {
			t.Errorf("%s = %d", name, w.Code)
		}
	}
	if w := serve(h, "POST", "/api/v1/sandboxes/box/destroy", host, map[string]string{"Origin": "http://" + host}, good); w.Code != http.StatusOK {
		t.Errorf("same-origin POST = %d", w.Code)
	}
}

func TestResponsesCarryStrictSecurityHeaders(t *testing.T) {
	_, h := testAuth(t, "127.0.0.1:8080")
	for _, w := range []*httptest.ResponseRecorder{serve(h, "GET", "/", "127.0.0.1:8080", nil), serve(h, "GET", "/", "attacker.example", nil)} {
		csp := w.Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") || strings.Contains(csp, "unsafe") || strings.Contains(csp, "*") {
			t.Errorf("CSP %q", csp)
		}
		if w.Header().Get("X-Frame-Options") != "DENY" || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("headers %v", w.Header())
		}
	}
}
