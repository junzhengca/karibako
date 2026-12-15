//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/junzhengca/karibako/internal/durable"
	"github.com/junzhengca/karibako/internal/project"
)

const WindowsGuestBridgePath = `C:\ProgramData\Karibako\karibako-guestbridge.exe`

var hostOS = runtime.GOOS

var instanceName = regexp.MustCompile("^[a-z][a-z0-9-]{0,31}$")

var reservedName = regexp.MustCompile("^(con|prn|aux|nul|com[1-9]|lpt[1-9])$")

func ValidName(name string) bool {
	return instanceName.MatchString(name) && !reservedName.MatchString(name)
}

func command(args []string) (string, error) {
	if len(args) == 0 || args[0] == "" {
		return "", errors.New("missing guest command")
	}
	quoted := make([]string, len(args))
	for i, a := range args {
		if strings.ContainsRune(a, 0) {
			return "", errors.New("NUL in guest argument")
		}
		quoted[i] = "'" + strings.ReplaceAll(a, "'", "'\\''") + "'"
	}
	return "cd /workspace && exec " + strings.Join(quoted, " "), nil
}

func windowsCommand(args []string) (string, error) {
	if len(args) == 0 || args[0] == "" {
		return "", errors.New("missing guest command")
	}
	for _, a := range args {
		if strings.ContainsRune(a, 0) {
			return "", errors.New("NUL in guest argument")
		}
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return "", err
	}
	return WindowsGuestBridgePath + " exec " + base64.RawURLEncoding.EncodeToString(raw), nil
}

type Store struct{ Home string }
type Spec struct {
	Labels map[string]string `json:"labels,omitempty"`

	StateVersion int                 `json:"state_version,omitempty"`
	Name         string              `json:"name"`
	ID           string              `json:"id"`
	CPUs         int                 `json:"cpus"`
	MemoryMiB    int                 `json:"memory_mib"`
	InitialHEAD  string              `json:"initial_head,omitempty"`
	Imported     bool                `json:"imported"`
	DiskGiB      int                 `json:"disk_gib,omitempty"`
	Repo         string              `json:"repo,omitempty"`
	ConfigPath   string              `json:"config_path,omitempty"`
	Tasks        map[string][]string `json:"tasks,omitempty"`
	TaskNeeds    map[string][]string `json:"task_needs,omitempty"`
	Services     []project.Service   `json:"services,omitempty"`
	GuestInit    string              `json:"guest_init,omitempty"`
	GuestOS      string              `json:"guest_os,omitempty"`
	Firmware     string              `json:"firmware,omitempty"`

	Forwards map[string]int `json:"forwards,omitempty"`
	// ArtifactsMiB is the project's export quota; records from earlier releases omit it and use the host maximum.
	ArtifactsMiB int `json:"artifacts_mib,omitempty"`

	WorkspacePaths []string `json:"workspace_paths,omitempty"`
	// CreatedAt is unset in records from earlier releases.
	CreatedAt time.Time `json:"created_at,omitzero"`
}

func (sp Spec) EffectiveGuestOS() string {
	if sp.GuestOS == "" {
		return project.GuestLinux
	}
	return sp.GuestOS
}

func (sp Spec) IsWindowsGuest() bool {
	return sp.EffectiveGuestOS() == project.GuestWindows
}

func (sp Spec) EffectiveFirmware() string {
	if sp.Firmware != "" {
		return sp.Firmware
	}
	if sp.IsWindowsGuest() || GuestArch == "arm64" {
		return project.FirmwareUEFI
	}
	return project.FirmwareBIOS
}

// ProtocolVersion identifies the CLI, supervisor and guest bridge protocol this
// build speaks. Bump it with any change a previous release's peer cannot handle.
const ProtocolVersion = 1

type runtimeInfo struct {
	Control          string
	SSH              string
	Token            string
	Instance         string
	InstructionTimed bool   `json:",omitempty"`
	Executable       string `json:",omitempty"`
	Version          string `json:",omitempty"`
	// Channel names the QEMU control chardev transport; records from earlier releases omit it and use loopback TCP.
	Channel string `json:",omitempty"`
}

// Reasons StoreHomeSource reports for the selected data directory.
const (
	HomeFromEnv     = "KARIBAKO_HOME"
	HomeDefault     = "default"
	HomeLegacyCache = "legacy_cache"
)

// StoreHome resolves the selected data directory without creating it.
func StoreHome() (string, error) {
	h, _, err := StoreHomeSource()
	return h, err
}

// StoreHomeSource resolves the data directory and why it was selected. A
// home that an earlier release created in the OS cache directory stays in
// use, so an upgrade never moves it or hides its sandboxes.
func StoreHomeSource() (string, string, error) {
	if h := os.Getenv("KARIBAKO_HOME"); h != "" {
		h, err := filepath.Abs(h)
		return h, HomeFromEnv, err
	}
	if base, err := os.UserCacheDir(); err == nil && hostOS != "windows" {
		legacy := filepath.Join(base, "Karibako")
		if info, err := os.Stat(legacy); err == nil && info.IsDir() {
			return legacy, HomeLegacyCache, nil
		}
	}
	h, err := defaultDataHome()
	return h, HomeDefault, err
}

func defaultDataHome() (string, error) {
	switch hostOS {
	case "windows":
		// %LocalAppData% is already a non-roaming data location.
		base, err := os.UserCacheDir()
		return filepath.Join(base, "Karibako"), err
	case "darwin":
		// Karibako itself holds the installer's releases directory.
		base, err := os.UserHomeDir()
		return filepath.Join(base, "Library", "Application Support", "Karibako", "data"), err
	}
	base := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "karibako"), nil
}

func Open() (Store, error) {
	h, err := StoreHome()
	if err != nil {
		return Store{}, err
	}
	for _, sub := range privateStoreDirs {
		if err := privateDir(filepath.Join(h, sub)); err != nil {
			return Store{}, err
		}
	}
	restrictHome(h)
	return Store{h}, nil
}

func (s Store) Dir(name string) (string, error) {
	if !ValidName(name) {
		return "", fmt.Errorf("invalid sandbox name %q (use lowercase letters, numbers, and hyphens)", name)
	}
	return filepath.Join(s.Home, "instances", name), nil
}

func (s Store) Read(name string) (Spec, error) {
	dir, err := s.Dir(name)
	if err != nil {
		return Spec{}, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "instance.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = clierr.With(err, clierr.UnknownInstance)
		}
		return Spec{}, err
	}
	sp, err := decodeSpec(data)
	if err != nil {
		return sp, err
	}
	if sp.Name != name || len(sp.ID) != 32 {
		return sp, clierr.With(errors.New("invalid instance record"), clierr.IncompatibleState)
	}
	switch sp.GuestOS {
	case "", project.GuestLinux:
	case project.GuestWindows:
		if hostOS != "windows" {
			return sp, clierr.With(errors.New("Windows guest VMs are only supported on Windows hosts"), clierr.IncompatibleState)
		}
	default:
		return sp, clierr.With(fmt.Errorf("unsupported guest_os %q in instance record", sp.GuestOS), clierr.IncompatibleState)
	}
	switch sp.GuestInit {
	case "", "systemd", "custom":
	default:
		return sp, clierr.With(fmt.Errorf("unsupported guest_init %q in instance record", sp.GuestInit), clierr.IncompatibleState)
	}
	switch sp.Firmware {
	case "", project.FirmwareBIOS, project.FirmwareUEFI:
	default:
		return sp, clierr.With(fmt.Errorf("unsupported firmware %q in instance record", sp.Firmware), clierr.IncompatibleState)
	}
	return sp, nil
}

func (s Store) Lock(name string) (*os.File, error) {
	dir, err := s.Dir(name)
	if err != nil {
		return nil, err
	}
	lock, err := sandboxLock(filepath.Join(s.Home, "locks", name+".lock"), true)
	if lockBusy(err) {
		return nil, fmt.Errorf("sandbox %s is busy (%s): %w", name, s.sessionOwners(name), err)
	}
	if err != nil {
		return nil, err
	}
	if err := migrateRecord(dir); err != nil {
		lock.Close()
		return nil, fmt.Errorf("migrate sandbox %s state: %w", name, err)
	}
	return lock, nil
}

// LockPackInstall serializes publication of pack versions and cleanup of interrupted staging.
func (s Store) LockPackInstall() (*os.File, error) {
	lock, err := acquire(filepath.Join(s.Home, "locks", ".pack-install.lock"))
	if lockBusy(err) {
		return nil, errors.New("a pack installation is already in progress")
	}
	return lock, err
}

func acquire(path string) (*os.File, error) {
	return fileLock(path, true)
}

func (s Store) SessionLock(name string) (*os.File, error) {
	if _, err := s.Dir(name); err != nil {
		return nil, err
	}
	return sandboxLock(filepath.Join(s.Home, "locks", name+".lock"), false)
}

// lockWait holds the global --lock-timeout. Zero keeps sandbox locks non-blocking.
var lockWait struct {
	ctx     context.Context
	timeout time.Duration
}

// SetLockTimeout makes sandbox locks retry until timeout or until ctx ends.
func SetLockTimeout(ctx context.Context, timeout time.Duration) {
	lockWait.ctx, lockWait.timeout = ctx, timeout
}

// sandboxLock polls the non-blocking lock with backoff, so Ctrl-C and the
// deadline stay responsive.
func sandboxLock(path string, exclusive bool) (*os.File, error) {
	deadline := time.Now().Add(lockWait.timeout)
	delay := 10 * time.Millisecond
	for {
		f, err := fileLock(path, exclusive)
		remaining := time.Until(deadline)
		if !lockBusy(err) || remaining <= 0 {
			if lockBusy(err) && lockWait.timeout > 0 {
				err = fmt.Errorf("waited %s: %w", lockWait.timeout, err)
			}
			return f, err
		}
		select {
		case <-lockWait.ctx.Done():
			return nil, fmt.Errorf("stopped waiting for a busy lock: %w", lockWait.ctx.Err())
		case <-time.After(min(delay, remaining)):
		}
		delay = min(2*delay, time.Second)
	}
}

func fileLock(path string, exclusive bool) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	err = lockFile(f, exclusive)
	if err != nil {
		f.Close()
		if lockBusy(err) {
			err = clierr.With(err, clierr.BusyLock)
		}
		return nil, fmt.Errorf("sandbox operation in progress: %w", err)
	}
	return f, nil
}

func newID() string { var buf [16]byte; rand.Read(buf[:]); return hex.EncodeToString(buf[:]) }
func readJSON(path string, dst any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}
func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(data, '\n'))
}

func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".state-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return durable.Rename(f.Name(), path)
}
