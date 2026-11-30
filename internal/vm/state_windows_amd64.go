package vm

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/junzhengca/karibako/internal/project"

	"golang.org/x/sys/windows"
)

var instanceName = regexp.MustCompile("^[a-z][a-z0-9-]{0,31}$")

func ValidName(name string) bool {
	return instanceName.MatchString(name) && filepath.IsLocal(name)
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

type Store struct{ Home string }
type Spec struct {
	Name        string              `json:"name"`
	ID          string              `json:"id"`
	CPUs        int                 `json:"cpus"`
	MemoryMiB   int                 `json:"memory_mib"`
	InitialHEAD string              `json:"initial_head,omitempty"`
	Imported    bool                `json:"imported"`
	DiskGiB     int                 `json:"disk_gib,omitempty"`
	Repo        string              `json:"repo,omitempty"`
	Tasks       map[string][]string `json:"tasks,omitempty"`
	Services    []project.Service   `json:"services,omitempty"`
}
type runtimeInfo struct {
	Control  string
	SSH      string
	Token    string
	Instance string
}

func Open() (Store, error) {
	h := os.Getenv("KARIBAKO_HOME")
	if h == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return Store{}, err
		}
		h = filepath.Join(base, "Karibako")
	}
	h, err := filepath.Abs(h)
	if err != nil {
		return Store{}, err
	}
	for _, sub := range []string{"instances", "locks"} {
		if err := privateDir(filepath.Join(h, sub)); err != nil {
			return Store{}, err
		}
	}
	return Store{h}, nil
}

func privateDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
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
	var sp Spec
	if err := readJSON(filepath.Join(dir, "instance.json"), &sp); err != nil {
		return sp, err
	}
	if sp.Name != name || len(sp.ID) != 32 {
		return sp, errors.New("invalid instance record")
	}
	return sp, nil
}

func (s Store) Lock(name string) (*os.File, error) {
	if _, err := s.Dir(name); err != nil {
		return nil, err
	}
	return acquire(filepath.Join(s.Home, "locks", name+".lock"))
}
func acquire(path string) (*os.File, error) {
	return fileLock(path, windows.LOCKFILE_EXCLUSIVE_LOCK)
}

func (s Store) SessionLock(name string) (*os.File, error) {
	if _, err := s.Dir(name); err != nil {
		return nil, err
	}
	return fileLock(filepath.Join(s.Home, "locks", name+".lock"), 0)
}

func fileLock(path string, flags uint32) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	err = windows.LockFileEx(windows.Handle(f.Fd()), flags|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
	if err != nil {
		f.Close()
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
	f, err := os.CreateTemp(filepath.Dir(path), ".state-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(append(data, '\n')); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
