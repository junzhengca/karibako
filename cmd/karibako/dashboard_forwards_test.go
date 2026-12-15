//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/junzhengca/karibako/internal/dashboard"
	"github.com/junzhengca/karibako/internal/vm"
)

func TestDashboardManagesProjectForwards(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	t.Setenv("KARIBAKO_HOME", home)
	const id = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	writeInstance := func(name, id string) string {
		t.Helper()
		dir := filepath.Join(home, "instances", name)
		record := `{"name":"` + name + `","id":"` + id + `","cpus":2,"memory_mib":2048,"forwards":{"web":3000}}`
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "instance.json"), []byte(record), 0600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	dir := writeInstance("running-box", id)
	writeInstance("stopped-box", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")

	// A fake supervisor stands in for the running sandbox's control endpoint.
	var mu sync.Mutex
	var active []vm.ManagedForward
	var calls []string
	supervisor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			http.Error(w, "bad token", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/status" {
			w.Write([]byte(id))
			return
		}
		mu.Lock()
		defer mu.Unlock()
		q := r.URL.Query()
		calls = append(calls, r.Method+" "+q.Encode())
		switch r.Method {
		case http.MethodPost:
			if q.Get("name") != "web" || q.Get("host_port") != "0" || q.Get("guest_port") != "3000" {
				http.Error(w, "unexpected request", http.StatusBadRequest)
				return
			}
			active = append(active, vm.ManagedForward{ID: strings.Repeat("c", 32), Name: "web", Host: "127.0.0.1:43210", HostPort: 43210, Guest: "127.0.0.1:3000", GuestPort: 3000})
			json.NewEncoder(w).Encode(active[0])
		case http.MethodDelete:
			if len(active) == 0 || q.Get("id") != active[0].ID {
				http.Error(w, "no such forward", http.StatusConflict)
				return
			}
			active = nil
			w.WriteHeader(http.StatusNoContent)
		default:
			json.NewEncoder(w).Encode(append([]vm.ManagedForward{}, active...))
		}
	}))
	defer supervisor.Close()
	runtime := `{"Control":"` + supervisor.Listener.Addr().String() + `","Token":"secret","Instance":"` + id + `"}`
	if err := os.WriteFile(filepath.Join(dir, "runtime.json"), []byte(runtime), 0600); err != nil {
		t.Fatal(err)
	}

	// Serve through the same token and origin checks as karibako dashboard.
	auth := dashboard.NewAuth(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 4242})
	server := auth.Wrap(dashboard.Handler(dashboardAPI()))
	signIn := httptest.NewRecorder()
	server.ServeHTTP(signIn, httptest.NewRequest("GET", auth.LaunchURL(), nil))
	cookies := signIn.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("sign-in set cookies %v", cookies)
	}
	do := func(method, path, origin string, signedIn bool, want int) map[string]any {
		t.Helper()
		request := httptest.NewRequest(method, "http://127.0.0.1:4242/api/v1/sandboxes/"+path, nil)
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		if signedIn {
			request.AddCookie(cookies[0])
		}
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		if response.Code != want {
			t.Fatalf("%s %s = %d %s, want %d", method, path, response.Code, response.Body, want)
		}
		var body map[string]any
		if response.Code != http.StatusNoContent && strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") {
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("%s %s body %s: %v", method, path, response.Body, err)
			}
		}
		return body
	}
	const self = "http://127.0.0.1:4242"
	items := func() []any {
		t.Helper()
		got, _ := do("GET", "running-box/forwards", "", true, http.StatusOK)["items"].([]any)
		return got
	}

	if got := items(); len(got) != 0 {
		t.Fatalf("forwards before start = %v", got)
	}
	do("POST", "running-box/forwards/project/web", "http://attacker.example", true, http.StatusForbidden)
	do("POST", "running-box/forwards/project/web", "", true, http.StatusForbidden)
	do("POST", "running-box/forwards/project/web", self, false, http.StatusUnauthorized)
	do("POST", "running-box/forwards/project/missing", self, true, http.StatusNotFound)
	if len(calls) != 1 {
		t.Fatalf("refused requests reached the supervisor: %v", calls)
	}
	if started := do("POST", "running-box/forwards/project/web", self, true, http.StatusCreated); started["name"] != "web" || started["host_port"] != float64(43210) {
		t.Fatalf("started %v", started)
	}
	got := items()
	if len(got) != 1 || got[0].(map[string]any)["id"] != strings.Repeat("c", 32) {
		t.Fatalf("forwards after start = %v", got)
	}
	do("DELETE", "running-box/forwards/"+strings.Repeat("c", 32), "http://attacker.example", true, http.StatusForbidden)
	do("DELETE", "running-box/forwards/"+strings.Repeat("c", 32), self, true, http.StatusNoContent)
	if got := items(); len(got) != 0 {
		t.Fatalf("forwards after stop = %v", got)
	}
	do("DELETE", "running-box/forwards/"+strings.Repeat("c", 32), self, true, http.StatusConflict)
	if body := do("GET", "stopped-box/forwards", "", true, http.StatusConflict); !strings.Contains(body["message"].(string), "running sandbox") {
		t.Fatalf("stopped sandbox = %v", body)
	}
	for _, name := range []string{"gone-box", "Not_A_Name"} {
		if body := do("POST", name+"/forwards/project/web", self, true, http.StatusNotFound); body["code"] != "unknown_instance" {
			t.Fatalf("missing %s = %v", name, body)
		}
	}
}
