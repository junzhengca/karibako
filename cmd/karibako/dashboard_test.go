//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/vm"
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

func TestDashboardSandboxesMatchListJSON(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	t.Setenv("KARIBAKO_HOME", home)
	api := dashboardAPI()
	get := func() string {
		t.Helper()
		response := httptest.NewRecorder()
		api.ServeHTTP(response, httptest.NewRequest("GET", "/api/v1/sandboxes", nil))
		if response.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/sandboxes = %d %s", response.Code, response.Body)
		}
		return response.Body.String()
	}
	if body := get(); !strings.Contains(body, `"items": []`) {
		t.Fatalf("new data home = %s", body)
	}
	dir := filepath.Join(home, "instances", "stopped-box")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	record := `{"name":"stopped-box","id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","cpus":2,"memory_mib":2048,"imported":true,"repo":"/src/app","initial_head":"0123456789abcdef","labels":{"ticket":"334"},"created_at":"2026-01-02T03:04:05Z"}`
	if err := os.WriteFile(filepath.Join(dir, "instance.json"), []byte(record), 0600); err != nil {
		t.Fatal(err)
	}
	var list strings.Builder
	if err := cli(t.Context(), []string{"list", "--json"}, nil, &list, io.Discard); err != nil {
		t.Fatal(err)
	}
	body := get()
	if body != list.String() {
		t.Fatalf("API %s differs from list --json %s", body, list.String())
	}
	var got struct {
		Items []listRow `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil || len(got.Items) != 1 {
		t.Fatalf("decode %s: %v", body, err)
	}
	want := listRow{Name: "stopped-box", Imported: true, Labels: map[string]string{"ticket": "334"}, BootStage: "stopped", Repo: "/src/app",
		Commit: "0123456789abcdef", CPUs: 2, MemoryMiB: 2048, CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	if !reflect.DeepEqual(got.Items[0], want) {
		t.Fatalf("row %+v, want %+v", got.Items[0], want)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("listing changed the stopped sandbox: %v %v", entries, err)
	}
}

func TestDashboardSandboxDetailMatchesInspectJSON(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	t.Setenv("KARIBAKO_HOME", home)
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
	dir := filepath.Join(home, "instances", "stopped-box")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	record := `{"name":"stopped-box","id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","cpus":2,"memory_mib":2048,"imported":true,"repo":"/src/app","initial_head":"0123456789abcdef","labels":{"ticket":"335"},"forwards":{"8080":80},"created_at":"2026-01-02T03:04:05Z"}`
	if err := os.WriteFile(filepath.Join(dir, "instance.json"), []byte(record), 0600); err != nil {
		t.Fatal(err)
	}
	var inspect strings.Builder
	if err := cli(t.Context(), []string{"inspect", "stopped-box", "--json"}, nil, &inspect, io.Discard); err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	if err := json.Unmarshal([]byte(inspect.String()), &want); err != nil {
		t.Fatal(err)
	}
	detail := get("sandboxes/stopped-box", http.StatusOK)
	for key, value := range want {
		if !reflect.DeepEqual(detail[key], value) {
			t.Errorf("detail %s = %v, inspect --json has %v", key, detail[key], value)
		}
	}
	unavailable, _ := detail["unavailable"].(map[string]any)
	if detail["boot_stage"] != "stopped" || detail["latest_verified_export"] != "" || unavailable["overlay_allocated_bytes"] == nil ||
		!strings.HasPrefix(detail["ssh_config"].(string), "Host karibako-stopped-box-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa") {
		t.Fatalf("detail = %v", detail)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("viewing changed the stopped sandbox: %v %v", entries, err)
	}

	receipt := []byte(`{"head":"","artifacts_sha256":"unverified","instance_id":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}`)
	sum := sha256.Sum256(receipt)
	generation := filepath.Join(home, "exports", "gone-box", hex.EncodeToString(sum[:]))
	if err := os.MkdirAll(generation, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(generation, "receipt.json"), receipt, 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"gone-box", "Not_A_Name"} {
		if missing := get("sandboxes/"+name, http.StatusNotFound); missing["code"] != string(clierr.UnknownInstance) {
			t.Fatalf("missing %s = %v", name, missing)
		}
	}
	exports, _ := get("sandboxes/gone-box/exports", http.StatusOK)["items"].([]any)
	if len(exports) != 1 || exports[0].(map[string]any)["id"] != hex.EncodeToString(sum[:]) {
		t.Fatalf("surviving exports = %v", exports)
	}
}

func TestDashboardLifecycleActionsUseCLIGuardAndLocks(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	t.Setenv("KARIBAKO_HOME", home)
	api := dashboardAPI()
	post := func(path, body string, want int) apiError {
		t.Helper()
		request := httptest.NewRequest("POST", "/api/v1/sandboxes/"+path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := httptest.NewRecorder()
		api.ServeHTTP(response, request)
		var failure apiError
		if response.Code != want || json.Unmarshal(response.Body.Bytes(), &failure) != nil {
			t.Fatalf("POST %s = %d %s, want %d", path, response.Code, response.Body, want)
		}
		return failure
	}
	s, err := vm.Open()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "instances", "box")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// An unimported workspace cannot be checked, so only a typed discard may destroy it.
	record := `{"name":"box","id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","cpus":2,"memory_mib":2048}`
	if err := os.WriteFile(filepath.Join(dir, "instance.json"), []byte(record), 0600); err != nil {
		t.Fatal(err)
	}
	if got := post("missing/stop", "", http.StatusNotFound); got.Code != clierr.UnknownInstance {
		t.Fatalf("stop missing = %+v", got)
	}
	release, err := s.SessionOperation("box", "exec")
	if err != nil {
		t.Fatal(err)
	}
	if got := post("box/stop", "", http.StatusConflict); got.Code != clierr.BusyLock || !strings.Contains(got.Message, fmt.Sprintf("exec PID %d", os.Getpid())) {
		t.Fatalf("stop while busy = %+v", got)
	}
	release()
	if got := post("box/destroy", "", http.StatusInternalServerError); !strings.Contains(got.Message, "workspace state unknown") {
		t.Fatalf("guarded destroy = %+v", got)
	}
	if got := post("box/destroy", "discard=other", http.StatusBadRequest); got.Code != clierr.InvalidInput {
		t.Fatalf("discard with the wrong name = %+v", got)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("refused destroy removed the sandbox: %v", err)
	}
	post("box/destroy", "discard=box", http.StatusOK)
	if _, err := s.Read("box"); clierr.Of(err) != clierr.UnknownInstance {
		t.Fatalf("sandbox after discard: %v", err)
	}
}

func TestDashboardLogsFollowAsInertTextUntilTheBrowserLeaves(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	t.Setenv("KARIBAKO_HOME", home)
	dir := filepath.Join(home, "instances", "box")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "instance.json"), []byte(`{"name":"box","id":"0123456789abcdef0123456789abcdef"}`), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "console.log")
	if err := os.WriteFile(file, []byte("old\n<b>bold</b> \x1b[1;31mred\x1b[0m\x1b]0;title\x07\n"), 0600); err != nil {
		t.Fatal(err)
	}
	api := dashboardAPI()
	for path, want := range map[string]int{
		"sandboxes/gone/logs?source=console&tail=1": http.StatusNotFound,
		"sandboxes/box/logs?source=secrets&tail=1":  http.StatusBadRequest,
		"sandboxes/box/logs?source=console&tail=-1": http.StatusBadRequest,
		"sandboxes/box/logs?source=android&tail=1":  http.StatusNotFound,
	} {
		response := httptest.NewRecorder()
		api.ServeHTTP(response, httptest.NewRequest("GET", "/api/v1/"+path, nil))
		var failure apiError
		if response.Code != want || json.Unmarshal(response.Body.Bytes(), &failure) != nil || failure.Message == "" {
			t.Errorf("GET %s = %d %s, want %d", path, response.Code, response.Body, want)
		}
	}

	finished := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api.ServeHTTP(w, r)
		close(finished)
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/v1/sandboxes/box/logs?source=console&tail=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("stream = %d %s", response.StatusCode, response.Header)
	}
	lines := bufio.NewReader(response.Body)
	read := func(want string) {
		t.Helper()
		if got, err := lines.ReadString('\n'); err != nil || got != want {
			t.Fatalf("streamed %q, err %v, want %q", got, err, want)
		}
	}
	read("<b>bold</b> red\n")
	log, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	if _, err := io.WriteString(log, "\x1b[32mappended\x1b[0m\n"); err != nil {
		t.Fatal(err)
	}
	read("appended\n")
	cancel()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("the log follower kept running after the browser disconnected")
	}
}
