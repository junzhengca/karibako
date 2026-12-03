//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/junzhengca/karibako/internal/broker"
	"github.com/junzhengca/karibako/internal/project"
)

func TestRevokeServiceKeepsInstanceIdentityAndOtherBindings(t *testing.T) {
	t.Setenv("KARIBAKO_HOME", filepath.Join(t.TempDir(), "state"))
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	sp := Spec{Name: "one", ID: newID(), Services: []project.Service{
		{Name: "cache", Port: 9092},
		{Name: "other", Port: 9093},
	}}
	dir, _ := s.Dir(sp.Name)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(dir, "instance.json"), sp); err != nil {
		t.Fatal(err)
	}
	bindings := serviceBindings{grants: map[string]broker.Grant{
		"cache": {Name: "cache", Endpoint: "http://localhost"},
		"other": {Name: "other", Endpoint: "http://localhost"},
	}}
	wrong := sp
	wrong.ID = newID()
	if err := s.revokeService(wrong, "cache", &bindings); err == nil {
		t.Fatal("revocation targeted a replacement instance")
	}
	if _, ok := bindings.lookup("cache"); !ok {
		t.Fatal("stale request mutated the live binding")
	}

	// A running exec, shell or forward must not block revocation.
	session, err := s.SessionLock(sp.Name)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for range 2 {
		if err := s.revokeService(sp, "cache", &bindings); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := bindings.lookup("cache"); ok {
		t.Fatal("revoked binding is still available")
	}
	if _, ok := bindings.lookup("other"); !ok {
		t.Fatal("revocation removed an unrelated binding to the same endpoint")
	}
	final, err := s.Read(sp.Name)
	if err != nil {
		t.Fatal(err)
	}
	if final.ID != sp.ID || len(final.Services) != 2 || final.Services[0].Port != 0 || final.Services[1].Port != 9093 {
		t.Fatalf("wrong persisted bindings: %+v", final)
	}
}

func TestControlBindsRevocationToAuthenticatedInstance(t *testing.T) {
	calls := 0
	handler := controlHandler("token", "current", func(bool) {}, nil, func(name string) error {
		if name != "cache" {
			t.Fatalf("unexpected binding: %q", name)
		}
		calls++
		return nil
	}, nil)
	for _, tc := range []struct {
		token, id string
		status    int
	}{
		{"bad", "current", http.StatusForbidden},
		{"token", "stale", http.StatusConflict},
		{"token", "current", http.StatusNoContent},
	} {
		req := httptest.NewRequest(http.MethodPost, "/revoke-service?binding=cache&instance="+tc.id, nil)
		req.Header.Set("Authorization", "Bearer "+tc.token)
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, req)
		if result.Code != tc.status {
			t.Fatalf("status = %d, want %d", result.Code, tc.status)
		}
	}
	if calls != 1 {
		t.Fatalf("revoked %d times", calls)
	}
}
