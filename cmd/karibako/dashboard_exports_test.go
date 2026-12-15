//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/dashboard"
)

func TestDashboardReviewsExportGenerationOfDestroyedSandbox(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	t.Setenv("KARIBAKO_HOME", home)
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@localhost", "-c", "commit.gpgSign=false", "-c", "core.longpaths=true"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	stage, work := filepath.Join(home, "staging.git"), t.TempDir()
	if err := os.MkdirAll(stage, 0700); err != nil {
		t.Fatal(err)
	}
	git(stage, "init", "-q", "--bare", "--object-format=sha1")
	// Export refs exceed MAX_PATH on Windows.
	git(stage, "config", "core.longpaths", "true")
	git(work, "init", "-q", "--object-format=sha1")
	if err := os.WriteFile(filepath.Join(work, "hello"), []byte("imported\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git(work, "add", "hello")
	git(work, "commit", "-q", "-m", "import")
	initial := git(work, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(work, "hello"), []byte("<script>alert(1)</script>\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git(work, "commit", "-q", "-am", "guest commit")
	head := git(work, "rev-parse", "HEAD")

	// The receipt and staging refs a commit export leaves behind after its sandbox is destroyed.
	receipt := []byte(`{"head":"` + head + `","refs":{"refs/heads/work":"` + head + `"},"artifacts_sha256":"","instance_id":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","initial_head":"` + initial + `"}`)
	sum := sha256.Sum256(receipt)
	generation := hex.EncodeToString(sum[:])
	dir := filepath.Join(home, "exports", "gone-box", generation)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "receipt.json"), receipt, 0600); err != nil {
		t.Fatal(err)
	}
	pinned := "refs/karibako/exports/gone-box/" + generation + "/"
	git(work, "push", "-q", stage, head+":"+pinned+head, initial+":"+pinned+initial,
		initial+":refs/karibako/review/gone-box/"+head, head+":refs/heads/gone-box")

	api := dashboardAPI()
	get := func(path string, want int) map[string]any {
		t.Helper()
		response := httptest.NewRecorder()
		api.ServeHTTP(response, httptest.NewRequest("GET", "/api/v1/"+path, nil))
		var body map[string]any
		if response.Code != want || json.Unmarshal(response.Body.Bytes(), &body) != nil {
			t.Fatalf("GET %s = %d %s, want %d", path, response.Code, response.Body, want)
		}
		return body
	}
	got := get("sandboxes/gone-box/exports/"+generation, http.StatusOK)
	review, _ := got["review"].(string)
	if got["id"] != generation || got["head"] != head || got["commits"] != true || got["artifacts"] != false || got["verified"] != true ||
		!strings.Contains(review, "guest commit") || !strings.Contains(review, "-imported") || !strings.Contains(review, "+<script>alert(1)</script>") {
		t.Fatalf("generation = %v", got)
	}

	// A missing pinned ref fails verify-export, and the page still shows the diff.
	git(stage, "update-ref", "-d", pinned+initial)
	got = get("sandboxes/gone-box/exports/"+generation, http.StatusOK)
	if got["verified"] != false || got["verify_error"] == nil || got["review"] != review {
		t.Fatalf("tampered generation = %v", got)
	}

	for _, path := range []string{"gone-box/exports/" + strings.Repeat("0", 64), "gone-box/exports/not-a-generation", "Not_A_Name/exports/" + generation} {
		get("sandboxes/"+path, http.StatusNotFound)
	}

	auth := dashboard.NewAuth(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1})
	response := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/api/v1/sandboxes/gone-box/exports/"+generation, nil)
	request.Host = "127.0.0.1:1"
	auth.Wrap(dashboard.Handler(api)).ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated review = %d %s", response.Code, response.Body)
	}
}
