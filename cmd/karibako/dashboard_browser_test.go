//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/dashboard"
	"github.com/junzhengca/karibako/internal/workspace"
)

// fixtureAPI replays the recorded documents in testdata/dashboard in place of dashboardAPI, so browser tests
// need no VMs. It is defined only in this test file, so no CLI flag or release build can select it.
// GET and POST /api/v1/P answer testdata/dashboard/P.json; a path with no file answers 404 like a missing sandbox.
type fixtureAPI struct {
	mu    sync.Mutex
	posts []string // "PATH?FORM" for every POST, in order
}

func (f *fixtureAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		f.mu.Lock()
		f.posts = append(f.posts, path+"?"+r.PostForm.Encode())
		f.mu.Unlock()
	}
	body, err := os.ReadFile(filepath.Join("testdata", "dashboard", filepath.FromSlash(path)+".json"))
	if err != nil {
		apiJSON(w, http.StatusNotFound, apiError{clierr.UnknownInstance, "no fixture for " + path})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func (f *fixtureAPI) posted() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.posts...)
}

// The recorded documents must still decode into the types the real API serves, so a renamed field fails here
// instead of leaving the browser tests green against a stale fixture.
func TestDashboardFixturesMatchAPITypes(t *testing.T) {
	type envelope struct {
		SchemaVersion int `json:"schema_version"`
	}
	for path, value := range map[string]any{
		"sandboxes.json": &struct {
			envelope
			Items []listRow `json:"items"`
		}{},
		"sandboxes/web.json": &struct {
			envelope
			sandboxDetail
		}{},
		"sandboxes/gone/exports.json": &struct {
			envelope
			Items []workspace.ExportGeneration `json:"items"`
		}{},
	} {
		data, err := os.ReadFile(filepath.Join("testdata", "dashboard", path))
		if err != nil {
			t.Fatal(err)
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(value); err != nil {
			t.Errorf("%s no longer matches the API: %v", path, err)
		}
	}
}

func TestDashboardInBrowser(t *testing.T) {
	api := &fixtureAPI{}
	ln, err := dashboard.Listen("127.0.0.1", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	auth := dashboard.NewAuth(ln.Addr())
	served := make(chan error, 1)
	go func() { served <- dashboard.Serve(t.Context(), ln, auth.Wrap(dashboard.Handler(api))) }()
	// Cleanups run last first: close the browser, then stop the server.
	t.Cleanup(func() {
		if err := <-served; err != nil {
			t.Error(err)
		}
	})
	b := startBrowser(t, auth.LaunchURL())

	t.Run("fleet", func(t *testing.T) {
		b.waitFor(t, `document.querySelectorAll("#sandboxes tbody tr").length === 3`)
		row := b.eval(t, `[...document.querySelector("#sandboxes tbody tr").cells].map((cell) => cell.textContent).join("|")`)
		if !strings.HasPrefix(row.(string), "web|running|ready|ticket=352|/src/web|0123456789ab|4 vCPU, 4096 MiB, 32 GiB|") {
			t.Fatalf("first row = %q", row)
		}
		b.eval(t, `document.getElementById("label").value = "ticket=180"; document.getElementById("filters").dispatchEvent(new Event("input"))`)
		b.waitFor(t, `[...document.querySelectorAll("#sandboxes tbody tr td:first-child")].map((cell) => cell.textContent).join() === "api"`)
		b.eval(t, `document.getElementById("label").value = ""; document.getElementById("state").value = "running"; document.getElementById("filters").dispatchEvent(new Event("input"))`)
		b.waitFor(t, `[...document.querySelectorAll("#sandboxes tbody tr td:first-child")].map((cell) => cell.textContent).join() === "web"`)
		b.eval(t, `document.getElementById("search").value = "nothing"; document.getElementById("filters").dispatchEvent(new Event("input"))`)
		b.waitFor(t, `!document.getElementById("empty").hidden`)
	})

	t.Run("detail", func(t *testing.T) {
		b.eval(t, `document.getElementById("filters").reset(); document.getElementById("filters").dispatchEvent(new Event("input"))`)
		b.waitFor(t, `document.querySelector('#sandboxes a[href="#/sandboxes/web"]')`)
		b.eval(t, `document.querySelector('#sandboxes a[href="#/sandboxes/web"]').click()`)
		b.waitFor(t, `!document.getElementById("detail-found").hidden && document.getElementById("fleet").hidden`)
		summary := b.eval(t, `document.getElementById("detail-summary").textContent`).(string)
		for _, want := range []string{"running", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "unavailable: overlay disk not found", "4 vCPU, 4096 MiB, 32 GiB disk limit"} {
			if !strings.Contains(summary, want) {
				t.Errorf("summary %q lacks %q", summary, want)
			}
		}
		if inspect := b.eval(t, `document.getElementById("detail-inspect").textContent`).(string); !strings.Contains(inspect, `{"8080":80}`) {
			t.Errorf("inspect section %q lacks the forwards", inspect)
		}
		b.eval(t, `location.hash = "#/sandboxes/gone"`)
		b.waitFor(t, `!document.getElementById("detail-missing").hidden`)
		if exports := b.eval(t, `document.getElementById("detail-exports").textContent`).(string); !strings.Contains(exports, "HEAD abcdef012345") {
			t.Errorf("surviving exports = %q", exports)
		}
	})

	t.Run("guarded destroy", func(t *testing.T) {
		b.eval(t, `location.hash = "#/sandboxes/web"`)
		b.waitFor(t, `!document.getElementById("detail-found").hidden && document.getElementById("detail-name").textContent === "web"`)
		b.eval(t, `document.getElementById("lifecycle-destroy").click()`)
		b.waitFor(t, `!document.getElementById("destroy-guard").hidden`)
		if blockers := b.eval(t, `document.getElementById("destroy-blockers").children.length`); blockers != 2.0 {
			t.Fatalf("listed %v blockers", blockers)
		}
		if shown := b.eval(t, `[document.getElementById("destroy-confirm").hidden, document.getElementById("destroy-discard-confirm").disabled]`); fmt.Sprint(shown) != "[true true]" {
			t.Fatalf("plain destroy hidden, discard disabled = %v", shown)
		}
		typed := `(name) => { const input = document.getElementById("destroy-name"); input.value = name; input.dispatchEvent(new Event("input")); return document.getElementById("destroy-discard-confirm").disabled; }`
		if disabled := b.eval(t, "("+typed+`)("we")`); disabled != true {
			t.Fatal("discard enabled before the full name was typed")
		}
		if disabled := b.eval(t, "("+typed+`)("web")`); disabled != false {
			t.Fatal("discard still disabled after typing the name")
		}
		if got := api.posted(); !slices.Equal(got, []string{"sandboxes/web/destroy-check?"}) {
			t.Fatalf("posted before confirming: %q", got)
		}
		b.eval(t, `document.getElementById("destroy-discard-confirm").click()`)
		b.waitFor(t, `!document.getElementById("fleet").hidden && document.getElementById("detail").hidden`)
		if got := api.posted(); !slices.Equal(got, []string{"sandboxes/web/destroy-check?", "sandboxes/web/destroy?discard=web"}) {
			t.Fatalf("posted %q", got)
		}
	})
}

// browser drives headless Chrome over --remote-debugging-pipe: NUL-terminated DevTools protocol JSON on fds 3 and 4.
type browser struct {
	send    *os.File
	receive *os.File
	read    *bufio.Reader
	id      int
	session string
}

// startBrowser opens url in headless Chrome, or skips when no browser is installed. Set KARIBAKO_TEST_BROWSER
// to a browser command to require the tests, as CI does.
func startBrowser(t *testing.T, url string) *browser {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the DevTools pipe needs extra file descriptors, which Windows does not pass")
	}
	names := []string{"google-chrome", "chromium", "chromium-browser"}
	if required := os.Getenv("KARIBAKO_TEST_BROWSER"); required != "" {
		names = []string{required}
	}
	path := ""
	for _, name := range names {
		if found, err := exec.LookPath(name); err == nil {
			path = found
			break
		}
	}
	switch {
	case path == "" && len(names) == 1:
		t.Fatalf("KARIBAKO_TEST_BROWSER=%s: not found", names[0])
	case path == "":
		t.Skip("no Chrome or Chromium on PATH; set KARIBAKO_TEST_BROWSER to run the dashboard browser tests")
	}
	toChrome, send, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	receive, fromChrome, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	// The page is our own loopback server, so Chrome's sandbox, which hosted runners restrict, adds nothing here.
	// A desktop keyring that never answers would block the cookie store, and with it every request.
	cmd := exec.Command(path, "--headless", "--remote-debugging-pipe", "--no-sandbox", "--no-first-run", "--no-default-browser-check",
		"--password-store=basic", "--user-data-dir="+t.TempDir(), "about:blank")
	cmd.ExtraFiles = []*os.File{toChrome, fromChrome}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	toChrome.Close()
	fromChrome.Close()
	b := &browser{send: send, receive: receive, read: bufio.NewReader(receive)}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		send.Close()
		receive.Close()
		if t.Failed() {
			t.Logf("browser stderr:\n%s", stderr.Bytes())
		}
	})
	var target struct {
		TargetID string `json:"targetId"`
	}
	b.call(t, "Target.createTarget", map[string]any{"url": "about:blank"}, &target)
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	b.call(t, "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &attached)
	b.session = attached.SessionID
	var navigated struct {
		ErrorText string `json:"errorText"`
	}
	if b.call(t, "Page.navigate", map[string]any{"url": url}, &navigated); navigated.ErrorText != "" {
		t.Fatalf("open %s: %s", url, navigated.ErrorText)
	}
	return b
}

// call sends one command and waits for its reply, discarding events.
func (b *browser) call(t *testing.T, method string, params any, result any) {
	t.Helper()
	b.id++
	command := map[string]any{"id": b.id, "method": method, "params": params}
	if b.session != "" {
		command["sessionId"] = b.session
	}
	message, err := json.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.send.Write(append(message, 0)); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	_ = b.receive.SetReadDeadline(time.Now().Add(30 * time.Second))
	for {
		line, err := b.read.ReadBytes(0)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		var reply struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(line[:len(line)-1], &reply); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		if reply.ID != b.id {
			continue
		}
		if reply.Error != nil {
			t.Fatalf("%s: %s", method, reply.Error.Message)
		}
		if err := json.Unmarshal(reply.Result, result); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		return
	}
}

// eval runs expression in the page and returns its JSON value.
func (b *browser) eval(t *testing.T, expression string) any {
	t.Helper()
	var reply struct {
		Result struct {
			Value any `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	b.call(t, "Runtime.evaluate", map[string]any{"expression": expression, "awaitPromise": true, "returnByValue": true}, &reply)
	if reply.ExceptionDetails != nil {
		t.Fatalf("%s: %s", expression, reply.ExceptionDetails.Exception.Description)
	}
	return reply.Result.Value
}

// waitFor polls condition until it is true; the app loads asynchronously and polls the API.
func (b *browser) waitFor(t *testing.T, condition string) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if b.eval(t, "Boolean("+condition+")") == true {
			return
		}
	}
	t.Fatalf("timed out waiting for %s; page %v: %v", condition, b.eval(t, `location.href`), b.eval(t, `document.documentElement.outerHTML`))
}
