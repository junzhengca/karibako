package dashboard

import (
	"crypto/rand"
	"crypto/subtle"
	"net"
	"net/http"
	"sync/atomic"
)

// SignInPath exchanges the one-time launch code for the session cookie.
const SignInPath = "/session"

// securityHeaders forbid inline scripts, third-party origins, and framing.
var securityHeaders = map[string]string{
	"Content-Security-Policy": "default-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'",
	"X-Frame-Options":         "DENY",
	"X-Content-Type-Options":  "nosniff",
	"Referrer-Policy":         "no-referrer",
	"Cache-Control":           "no-store",
}

// Auth admits only the browser that redeemed the launch code, on the bound address, from the dashboard's own origin.
type Auth struct {
	addr    string // host:port the server is bound to
	cookie  string
	code    string
	session string
	used    atomic.Bool
}

// NewAuth makes fresh random secrets for one launch of the server bound to addr.
func NewAuth(addr net.Addr) *Auth {
	a := &Auth{addr: addr.String(), code: rand.Text(), session: rand.Text()}
	_, port, _ := net.SplitHostPort(a.addr)
	// Browsers share cookies across ports, so name the cookie per port.
	a.cookie = "karibako_session_" + port
	return a
}

// LaunchURL is the URL to open once; it signs the browser in and redirects to the app.
func (a *Auth) LaunchURL() string {
	return "http://" + a.addr + SignInPath + "?code=" + a.code
}

// Wrap checks every request before next sees it. Add API routes to next; they inherit these checks.
func (a *Auth) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for name, value := range securityHeaders {
			w.Header().Set(name, value)
		}
		if !a.hostAllowed(r.Host) {
			http.Error(w, "unexpected Host header", http.StatusForbidden)
			return
		}
		if !a.originAllowed(r) {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		if r.URL.Path == SignInPath {
			a.signIn(w, r)
			return
		}
		if c, err := r.Cookie(a.cookie); err != nil || !equal(c.Value, a.session) {
			http.Error(w, "missing or invalid dashboard session; open the URL printed by karibako dashboard", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *Auth) signIn(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || !equal(r.URL.Query().Get("code"), a.code) || !a.used.CompareAndSwap(false, true) {
		http.Error(w, "invalid or already used sign-in code; restart karibako dashboard", http.StatusUnauthorized)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: a.cookie, Value: a.session, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// hostAllowed defeats DNS rebinding: a rebound name never equals the bound IP literal.
func (a *Auth) hostAllowed(host string) bool {
	if host == a.addr {
		return true
	}
	// With --unsafe-allow-remote on a wildcard address, accept any IP literal on the bound port.
	boundHost, boundPort, _ := net.SplitHostPort(a.addr)
	h, p, err := net.SplitHostPort(host)
	bound := net.ParseIP(boundHost)
	return err == nil && p == boundPort && bound != nil && bound.IsUnspecified() && net.ParseIP(h) != nil
}

// originAllowed requires a same-origin Origin on state-changing requests and refuses any foreign Origin,
// which also covers WebSocket handshakes.
func (a *Auth) originAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions
	}
	return origin == "http://"+r.Host
}

func equal(got, want string) bool {
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}
