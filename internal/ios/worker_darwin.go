package ios

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hashicorp/yamux"
)

var instanceID = regexp.MustCompile(`^[0-9a-f]{32}$`)
var deviceID = regexp.MustCompile(`^[0-9A-Fa-f-]{36}$`)
var schemeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._+-]{0,95}$`)

func appleCommand(ctx context.Context, command string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != syscall.ESRCH {
			return err
		}
		return os.ErrProcessDone
	}
	cmd.WaitDelay = 3 * time.Second
	return cmd
}

func simctl(ctx context.Context, args ...string) ([]byte, error) {
	out, err := appleCommand(ctx, "/usr/bin/xcrun", append([]string{"simctl"}, args...)...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("simctl %s: %w: %s", args[0], err, out)
	}
	return out, nil
}

func bootDevice(ctx context.Context, id string, log io.Writer) ([]byte, error) {
	out, err := simctl(ctx, "bootstatus", id, "-b")
	var exit *exec.ExitError
	if ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != int(syscall.ETIMEDOUT) {
		return out, err
	}
	// CoreSimulator can time out while binding launchd for a fresh device.
	fmt.Fprintf(log, "Retrying iOS Simulator boot after timeout: %v\n", err)
	reset, cancel := context.WithTimeout(ctx, 20*time.Second)
	_, _ = simctl(reset, "shutdown", id)
	cancel()
	return simctl(ctx, "bootstatus", id, "-b")
}

type simulator struct {
	Name                 string
	UDID                 string
	State                string
	DeviceTypeIdentifier string
	IsAvailable          bool
}

func listDevices(ctx context.Context) (map[string][]simulator, error) {
	var list struct {
		Devices map[string][]simulator
	}
	out, err := simctl(ctx, "list", "devices", "--json")
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal(out, &list)
	return list.Devices, err
}

func removeDevices(name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), CleanupTimeout)
	defer cancel()
	list, err := listDevices(ctx)
	if err != nil {
		return err
	}
	for _, devices := range list {
		for _, dev := range devices {
			if dev.Name != name {
				continue
			}
			if dev.State != "Shutdown" {
				_, _ = simctl(ctx, "shutdown", dev.UDID)
			}
			if _, err := simctl(ctx, "delete", dev.UDID); err != nil {
				return err
			}
		}
	}
	return nil
}

func provisionDevice(ctx context.Context, name, runtime, device, template string) ([]byte, error) {
	if template == "" {
		return simctl(ctx, "create", name, device, runtime)
	}
	list, err := listDevices(ctx)
	if err != nil {
		return nil, err
	}
	for _, candidate := range list[runtime] {
		if strings.EqualFold(candidate.UDID, template) && candidate.DeviceTypeIdentifier == device &&
			candidate.State == "Shutdown" && candidate.IsAvailable {
			return simctl(ctx, "clone", candidate.UDID, name)
		}
	}
	return nil, fmt.Errorf("simulator template %s must be available, shut down, and match the requested runtime and device type", template)
}

func Worker(ctx context.Context, args []string, pipes Pipes, log io.Writer) (err error) {
	if len(args) < 4 || len(args) > 5 || !instanceID.MatchString(args[1]) ||
		(args[0] != "serve" && args[0] != "clean") || (len(args) == 5 && (args[0] != "serve" || !deviceID.MatchString(args[4]))) {
		return errors.New("invalid iOS worker arguments")
	}
	name := "karibako-" + args[1]
	if err := removeDevices(name); err != nil || args[0] == "clean" {
		return err
	}
	defer func() { err = errors.Join(err, removeDevices(name)) }()
	setup, cancel := context.WithTimeout(ctx, 45*time.Second)
	var template string
	if len(args) == 5 {
		template = args[4]
	}
	out, err := provisionDevice(setup, name, args[2], args[3], template)
	cancel()
	if err != nil {
		return err
	}
	id := strings.TrimSpace(string(out))
	if !deviceID.MatchString(id) {
		return fmt.Errorf("invalid device ID from simctl: %q", id)
	}
	fmt.Fprintf(log, "Karibako iOS Simulator: %s\n", id)
	mux, err := yamux.Server(pipes, MuxConfig(log))
	if err != nil {
		return err
	}
	defer mux.Close()
	ctx, cancel = context.WithCancel(ctx)
	defer cancel()
	var active sync.Mutex
	server := &http.Server{
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      19 * time.Minute,
		MaxHeaderBytes:    4096,
	}
	server.SetKeepAlivesEnabled(false)
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/device" {
			fmt.Fprintln(w, id)
			return
		}
		action, scheme, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		boot := r.URL.Path == "/boot" && r.ContentLength == 0
		build := (action == "test" || action == "build") && schemeName.MatchString(scheme)
		if r.Method != "POST" || (!boot && !build) || r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}
		if !active.TryLock() {
			http.Error(w, "the simulator already has an active build", http.StatusConflict)
			return
		}
		defer active.Unlock()
		if ctx.Err() != nil {
			return
		}
		job, release := context.WithTimeout(r.Context(), 18*time.Minute)
		defer release()
		var err error
		if boot {
			_, err = bootDevice(job, id, log)
			if err == nil {
				fmt.Fprintln(w, id)
			}
		} else {
			err = runJob(job, w, r, id, action, scheme, log)
		}
		if err != nil {
			fmt.Fprintln(log, err)
			http.Error(w, "iOS job failed; see supervisor logs", http.StatusBadRequest)
		}
	})
	stop := context.AfterFunc(ctx, func() { _ = mux.Close() })
	defer stop()
	// Closing the supervisor connection cancels active jobs before device deletion.
	go func() {
		<-mux.CloseChan()
		cancel()
	}()
	err = server.Serve(mux)
	cancel()
	_ = server.Close()
	active.Lock()
	//lint:ignore SA2001 waits for an active build to release the simulator
	active.Unlock()
	if errors.Is(err, yamux.ErrSessionShutdown) || errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func runJob(ctx context.Context, w http.ResponseWriter, r *http.Request, id, action, scheme string, log io.Writer) error {
	dir, err := os.MkdirTemp("", "karibako-xcode-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	src, artifacts := filepath.Join(dir, "src"), filepath.Join(dir, "artifacts")
	if err := os.Mkdir(src, 0700); err != nil {
		return err
	}
	if err := os.Mkdir(artifacts, 0700); err != nil {
		return err
	}
	var source io.Reader = http.MaxBytesReader(w, r.Body, transferLimit)
	if r.Header.Get("Content-Type") == "application/base64" {
		source = base64.NewDecoder(base64.StdEncoding, http.MaxBytesReader(w, r.Body, transferLimit*3/2))
	}
	if err := extractWorkspace(src, source); err != nil {
		return fmt.Errorf("unpack iOS workspace: %w", err)
	}
	args := []string{"-scheme", scheme, "-destination", "platform=iOS Simulator,id=" + id, "-destination-timeout", "120",
		"-derivedDataPath", filepath.Join(dir, "derived"), "-resultBundlePath", filepath.Join(artifacts, "tests.xcresult"),
		"-parallel-testing-enabled", "NO", "-jobs", "2", "-disableAutomaticPackageResolution",
		"CODE_SIGNING_ALLOWED=NO", "COMPILER_INDEX_STORE_ENABLE=NO"}
	if project := r.Header.Get("X-Karibako-Project"); project != "" {
		if !fs.ValidPath(project) || strings.ContainsAny(project, "\\:") {
			return errors.New("Xcode container must be a relative workspace path")
		}
		switch filepath.Ext(project) {
		case ".xcodeproj":
			args = append(args, "-project", "./"+project)
		case ".xcworkspace":
			args = append(args, "-workspace", "./"+project)
		default:
			return errors.New("Xcode container must be an .xcworkspace or .xcodeproj")
		}
	}
	if action == "test" {
		// Xcode shuts down devices it starts. Keep this one up for diagnostics.
		fmt.Fprintf(log, "%s iOS Simulator %s: waiting for boot\n", time.Now().Format(time.RFC3339), id)
		boot, err := bootDevice(ctx, id, log)
		if err != nil {
			return err
		}
		lines := fmt.Appendf(nil, "iOS Simulator %s booted\n%s", id, boot)
		if err := os.WriteFile(filepath.Join(artifacts, "simulator.log"), lines, 0600); err != nil {
			return err
		}
		captureScreenshot(ctx, artifacts, id, log)
	}
	fmt.Fprintf(log, "%s iOS Simulator %s: xcodebuild %s %s\n", time.Now().Format(time.RFC3339), id, action, scheme)
	file, err := os.Create(filepath.Join(artifacts, "xcodebuild.log"))
	if err != nil {
		return err
	}
	build, cancelBuild := context.WithTimeout(ctx, 16*time.Minute)
	defer cancelBuild()
	cmd := appleCommand(build, "/usr/bin/xcodebuild", append(args, action)...)
	cmd.Dir = src
	output := io.MultiWriter(file, log)
	cmd.Stdout, cmd.Stderr = output, output
	var status int
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			file.Close()
			return err
		}
		status = exit.ExitCode()
		if status < 0 {
			status = 1
		}
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(artifacts, "xcodebuild.status"), fmt.Appendf(nil, "%d\n", status), 0600); err != nil {
		return err
	}
	result := filepath.Join(artifacts, "tests.xcresult")
	if _, err := os.Stat(result); err == nil {
		// Keep Xcode's internal filenames intact inside a portable artifact.
		archive := appleCommand(ctx, "/usr/bin/ditto", "-c", "-k", "--keepParent", result, result+".zip")
		if out, err := archive.CombinedOutput(); err != nil {
			return fmt.Errorf("archive Xcode result bundle: %w: %s", err, out)
		}
		if err := os.RemoveAll(result); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if action == "test" && ctx.Err() == nil {
		collectDiagnostics(ctx, artifacts, id, log)
	}
	archive, err := os.CreateTemp(dir, "results-*.tar.gz")
	if err != nil {
		return err
	}
	defer archive.Close()
	if err := archiveArtifacts(artifacts, archive); err != nil {
		return err
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/gzip")
	http.ServeContent(w, r, "results.tar.gz", time.Time{}, archive)
	return nil
}

func captureScreenshot(ctx context.Context, dest, id string, log io.Writer) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	pending := filepath.Join(dest, "pending-screen.png")
	defer os.Remove(pending)
	if _, err := simctl(ctx, "io", id, "screenshot", pending); err != nil {
		fmt.Fprintln(log, err)
		return
	}
	if err := os.Rename(pending, filepath.Join(dest, "screen.png")); err != nil {
		fmt.Fprintln(log, err)
	}
}

func collectDiagnostics(ctx context.Context, dest, id string, log io.Writer) {
	captureScreenshot(ctx, dest, id, log)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := simctl(ctx, "spawn", id, "log", "show", "--last", "2m", "--style", "compact",
		"--predicate", `process == "xctest" OR process == "testmanagerd" OR subsystem BEGINSWITH "com.apple.dt."`)
	if err != nil {
		fmt.Fprintln(log, err)
	} else if err := os.WriteFile(filepath.Join(dest, "simulator-unified.log"), out, 0600); err != nil {
		fmt.Fprintln(log, err)
	}
	out, err = simctl(ctx, "getenv", id, "SIMULATOR_SHARED_RESOURCES_DIRECTORY")
	if err != nil {
		return
	}
	data := strings.TrimSpace(string(out))
	if !filepath.IsAbs(data) || filepath.Base(data) != "data" || !strings.EqualFold(filepath.Base(filepath.Dir(data)), id) {
		return
	}
	for _, name := range []string{"CrashReporter", "DiagnosticReports"} {
		src := filepath.Join(data, "Library", "Logs", name)
		if info, err := os.Lstat(src); err == nil && info.IsDir() {
			if err := os.CopyFS(filepath.Join(dest, "crashes", name), os.DirFS(src)); err != nil {
				fmt.Fprintln(log, err)
			}
		}
	}
}
