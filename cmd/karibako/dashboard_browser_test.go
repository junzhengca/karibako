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
// GET and POST /api/v1/P answer testdata/dashboard/P.json, and P?source=S answers the text log P/S.log.
// A path with no recording answers 404, as a missing sandbox does.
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
	file, kind := filepath.FromSlash(path)+".json", "application/json"
	if source := r.URL.Query().Get("source"); source != "" {
		file, kind = filepath.Join(filepath.FromSlash(path), source+".log"), "text/plain; charset=utf-8"
	}
	body, err := os.ReadFile(filepath.Join("testdata", "dashboard", file))
	if err != nil {
		apiJSON(w, http.StatusNotFound, apiError{clierr.UnknownInstance, "no fixture for " + r.URL.String()})
		return
	}
	w.Header().Set("Content-Type", kind)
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
		"sandboxes/web/exports.json": &struct {
			envelope
			Items []workspace.ExportGeneration `json:"items"`
		}{},
		"sandboxes/web/exports/" + strings.Repeat("2", 64) + ".json": &struct {
			envelope
			exportReviewDoc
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

	// Find controls the way a user does, by visible headings, labels, and button text, not by markup details.
	b := startBrowser(t, auth.LaunchURL(), `globalThis.ui ??= {
		text: () => document.body.innerText,
		visible: (e) => Boolean(e) && !e.closest("[hidden]"),
		section: (heading) => [...document.querySelectorAll("h2, h3")].find((h) => h.textContent.trim() === heading && ui.visible(h))?.closest("section"),
		field: (label) => [...document.querySelectorAll("label")].find((l) => l.textContent.trim().startsWith(label) && ui.visible(l))?.control,
		button: (text) => [...document.querySelectorAll("button, a")].find((e) => (e.textContent.trim() === text || e.title === text) && ui.visible(e)),
		set: (label, value) => {
			const field = ui.field(label);
			field.value = value;
			field.dispatchEvent(new Event("input", { bubbles: true }));
			field.dispatchEvent(new Event("change", { bubbles: true }));
		},
		rows: (heading) => [...ui.section(heading).querySelector("tbody").rows].map((row) => [...row.cells].map((cell) => cell.textContent).join("|")),
		names: () => ui.rows("Sandboxes").map((row) => row.split("|")[0]).join(),
	}`)

	t.Run("fleet", func(t *testing.T) {
		b.waitFor(t, `ui.section("Sandboxes") && ui.names() === "web,api,scratch"`)
		if row := b.eval(t, `ui.rows("Sandboxes")[0]`).(string); !strings.HasPrefix(row, "web|running|ready|ticket=352|/src/web|0123456789ab|4 vCPU, 4096 MiB, 32 GiB|") {
			t.Fatalf("first row = %q", row)
		}
		b.eval(t, `ui.set("Label", "ticket=180")`)
		b.waitFor(t, `ui.names() === "api"`)
		b.eval(t, `ui.set("Label", ""); ui.set("State", "running")`)
		b.waitFor(t, `ui.names() === "web"`)
		b.eval(t, `ui.set("Name", "nothing")`)
		b.waitFor(t, `ui.names() === "" && ui.text().includes("No sandboxes match.")`)
		b.eval(t, `ui.set("Name", ""); ui.set("State", "")`)
		b.waitFor(t, `ui.names() === "web,api,scratch"`)
	})

	t.Run("detail", func(t *testing.T) {
		b.eval(t, `ui.button("web").click()`)
		b.waitFor(t, `ui.section("Overview") && !ui.section("Sandboxes")`)
		summary := b.eval(t, `ui.section("Overview").innerText`).(string)
		for _, want := range []string{"running", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "unavailable: overlay disk not found", "4 vCPU, 4096 MiB, 32 GiB disk limit"} {
			if !strings.Contains(summary, want) {
				t.Errorf("overview %q lacks %q", summary, want)
			}
		}
		if inspect := b.eval(t, `ui.section("Inspect").innerText`).(string); !strings.Contains(inspect, `{"8080":80}`) {
			t.Errorf("inspect section %q lacks the forwards", inspect)
		}
		b.eval(t, `location.hash = "#/sandboxes/gone"`)
		b.waitFor(t, `ui.text().includes("This sandbox does not exist.") && ui.text().includes("instance bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb, HEAD abcdef012345")`)
	})

	t.Run("logs", func(t *testing.T) {
		b.eval(t, `location.hash = "#/sandboxes/web"`)
		// Guest output is shown as text, so markup in a log line never becomes an element.
		b.waitFor(t, `ui.section("Logs")?.innerText.includes("Booting Karibako guest\nkaribako-guest login: <b>not markup</b>")`)
		if elements := b.eval(t, `ui.section("Logs").querySelectorAll("b").length`); elements != 0.0 {
			t.Fatalf("a log line became %v elements", elements)
		}
		b.eval(t, `ui.set("Source", "supervisor")`)
		b.waitFor(t, `ui.section("Logs").innerText.includes("supervisor: guest bridge ready") && !ui.section("Logs").innerText.includes("Booting")`)
	})

	t.Run("export review", func(t *testing.T) {
		generation := strings.Repeat("2", 64)
		b.waitFor(t, `ui.button("Review export `+generation+`")`)
		b.eval(t, `ui.button("Review export `+generation+`").click()`)
		b.waitFor(t, `ui.text().includes("Export 222222222222")`)
		exports := b.eval(t, `ui.section("Exports").innerText`).(string)
		for _, want := range []string{"verified", "Render the greeting", "-<p>Hello</p>", `+<script>document.title = "injected"</script>`} {
			if !strings.Contains(exports, want) {
				t.Errorf("export review %q lacks %q", exports, want)
			}
		}
		// The diff is text: its script line must not run or become an element.
		if injected := b.eval(t, `document.title === "injected" || ui.section("Exports").querySelector("script") !== null`); injected != false {
			t.Fatal("the diff was rendered as markup")
		}
	})

	t.Run("guarded destroy", func(t *testing.T) {
		b.eval(t, `ui.button("Destroy…").click()`)
		b.waitFor(t, `ui.text().includes("Destroying now would lose:")`)
		lifecycle := b.eval(t, `ui.section("Lifecycle").innerText`).(string)
		for _, want := range []string{"working tree changes.", "unexported Git commits or refs."} {
			if !strings.Contains(lifecycle, want) {
				t.Errorf("guard %q lacks %q", lifecycle, want)
			}
		}
		if shown := b.eval(t, `[Boolean(ui.button("Destroy")), ui.button("Discard and destroy").disabled]`); fmt.Sprint(shown) != "[false true]" {
			t.Fatalf("plain destroy offered, discard disabled = %v", shown)
		}
		if disabled := b.eval(t, `ui.set("Type the sandbox name", "we"); ui.button("Discard and destroy").disabled`); disabled != true {
			t.Fatal("discard enabled before the full name was typed")
		}
		if disabled := b.eval(t, `ui.set("Type the sandbox name", "web"); ui.button("Discard and destroy").disabled`); disabled != false {
			t.Fatal("discard still disabled after typing the name")
		}
		if got := api.posted(); !slices.Equal(got, []string{"sandboxes/web/destroy-check?"}) {
			t.Fatalf("posted before confirming: %q", got)
		}
		b.eval(t, `ui.button("Discard and destroy").click()`)
		b.waitFor(t, `ui.section("Sandboxes") && !ui.section("Lifecycle")`)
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
	prelude string
}

// startBrowser opens url in headless Chrome, with prelude run before every evaluation, or skips when no browser is
// installed. Set KARIBAKO_TEST_BROWSER to a browser command to require the tests, as CI does.
func startBrowser(t *testing.T, url, prelude string) *browser {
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
	b := &browser{send: send, receive: receive, read: bufio.NewReader(receive), prelude: prelude}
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
	b.call(t, "Runtime.evaluate", map[string]any{"expression": b.prelude + ";\n" + expression, "awaitPromise": true, "returnByValue": true}, &reply)
	if reply.ExceptionDetails != nil {
		t.Fatalf("%s: %s", expression, reply.ExceptionDetails.Exception.Description)
	}
	return reply.Result.Value
}

// waitFor polls condition until it is true. The page may still be parsing and the app loads asynchronously,
// so a condition that throws counts as not yet true.
func (b *browser) waitFor(t *testing.T, condition string) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if b.eval(t, "(() => { try { return Boolean("+condition+"); } catch { return false; } })()") == true {
			return
		}
	}
	t.Fatalf("timed out waiting for %s; page %v: %v", condition, b.eval(t, `location.href`), b.eval(t, `document.body?.innerText`))
}
