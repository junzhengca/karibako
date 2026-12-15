//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/junzhengca/karibako/internal/clierr"
)

func TestDashboardServesAppAndAPIUntilCancelled(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	t.Setenv("KARIBAKO_HOME", home)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reader, writer := io.Pipe()
	status := make(chan int, 1)
	go func() {
		status <- runCLI(ctx, []string{"dashboard", "--no-open"}, nil, writer, io.Discard)
		writer.Close()
	}()
	line, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	launch := strings.TrimSpace(line)
	base, _, ok := strings.Cut(launch, "session?code=")
	if !strings.HasPrefix(launch, "http://127.0.0.1:") || !ok {
		t.Fatalf("printed URL %q", launch)
	}
	if response, err := http.Get(base); err != nil || response.Body.Close() != nil || response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET / without a session = %v %v", response, err)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	if response, err := client.Get(launch); err != nil || response.Body.Close() != nil || response.StatusCode != http.StatusOK || response.Request.URL.String() != base {
		t.Fatalf("GET launch URL = %v %v", response, err)
	}
	forged, err := http.NewRequest("POST", base+"api/v1/version", nil)
	if err != nil {
		t.Fatal(err)
	}
	forged.Header.Set("Origin", "http://attacker.example")
	if response, err := client.Do(forged); err != nil || response.Body.Close() != nil || response.StatusCode != http.StatusForbidden {
		t.Fatalf("forged cross-site POST = %v %v", response, err)
	}
	get := func(path string) (int, string) {
		t.Helper()
		response, err := client.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, string(body)
	}
	if code, body := get(""); code != http.StatusOK || !strings.Contains(body, `src="app.js"`) {
		t.Fatalf("GET / = %d %q", code, body)
	}
	if code, body := get("app.js"); code != http.StatusOK || !strings.Contains(body, `"/api/v1/"`) {
		t.Fatalf("GET /app.js = %d %q", code, body)
	}
	var build struct {
		SchemaVersion int    `json:"schema_version"`
		Version       string `json:"version"`
	}
	if code, body := get("api/v1/version"); code != http.StatusOK || json.Unmarshal([]byte(body), &build) != nil || build.SchemaVersion != jsonSchemaVersion || build.Version != version {
		t.Fatalf("GET /api/v1/version = %d %q", code, body)
	}
	var failure apiError
	if code, body := get("api/v1/missing"); code != http.StatusNotFound || json.Unmarshal([]byte(body), &failure) != nil || failure.Code != clierr.InvalidInput {
		t.Fatalf("GET /api/v1/missing = %d %q", code, body)
	}
	cancel()
	if got := <-status; got != 0 {
		t.Fatalf("dashboard exited %d after cancel", got)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("dashboard left files in KARIBAKO_HOME: %v", err)
	}
}

func TestDashboardRefusesRemoteAddressWithoutUnsafeFlag(t *testing.T) {
	var stderr strings.Builder
	if got := runCLI(t.Context(), []string{"--error-format=json", "dashboard", "--no-open", "--host", "0.0.0.0"}, nil, io.Discard, &stderr); got != 125 || !strings.Contains(stderr.String(), `"code":"invalid_input"`) {
		t.Fatalf("status %d, stderr %q", got, stderr.String())
	}
}
