// Package project resolves guest configuration and explicit, checkout-scoped host grants.
package project

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/junzhengca/karibako/internal/assets"
	"github.com/junzhengca/karibako/internal/broker"
	"github.com/junzhengca/karibako/internal/clierr"
	"github.com/pelletier/go-toml/v2"
)

const (
	GuestLinux   = "linux"
	GuestWindows = "windows"

	FirmwareBIOS = "bios"
	FirmwareUEFI = "uefi"
)

var (
	hostOS   = runtime.GOOS
	hostArch = runtime.GOARCH
)

func defaultLinuxFirmware() string {
	if hostArch == "arm64" {
		return FirmwareUEFI
	}
	return FirmwareBIOS
}

type Guest struct {
	Compatibility *GuestCompatibility `toml:"compatibility" json:"compatibility,omitempty"`
	Distro        string              `toml:"distro" json:"distro,omitempty"`
	URL           string              `toml:"url" json:"url,omitempty"`
	Init          string              `toml:"init" json:"init,omitempty"`
	ServiceSetup  string              `toml:"service_setup" json:"service_setup,omitempty"`
	Bootstrap     string              `toml:"bootstrap" json:"bootstrap,omitempty"`
	OS            string              `toml:"os" json:"os"`
	Image         string              `toml:"image" json:"image,omitempty"`
	ImageAlias    string              `toml:"image_alias" json:"image_alias,omitempty"`
	SHA256        string              `toml:"sha256" json:"sha256,omitempty"`
	Firmware      string              `toml:"firmware" json:"firmware,omitempty"`
}

type Config struct {
	Forwards map[string]int `json:"forwards,omitempty"`

	manifest         manifest
	packRequirements []resolvedPackRequirements
	Source           string                 `json:"-"`
	Profile          string                 `json:"profile,omitempty"`
	ResourceSources  map[string]string      `json:"-"`
	Guest            Guest                  `json:"guest"`
	CPUs             int                    `json:"vcpus"`
	MemoryMiB        int                    `json:"memory_mib"`
	DiskGiB          int                    `json:"disk_gib"`
	Tasks            map[string][]string    `json:"tasks,omitempty"`
	TaskOptions      map[string]TaskOptions `json:"task_options,omitempty"`
	Hooks            [][]string             `json:"hooks,omitempty"`
	Files            []File                 `json:"files,omitempty"`
	PackComponents   map[string][]string    `json:"pack_components,omitempty"`
	PackDisk         map[int]PackDiskBudget `json:"-"`
	PackSelections   []PackSelection        `json:"-"`
	Services         []Service              `json:"services,omitempty"`
	Limits           WorkspaceLimits        `json:"-"`
}

func DefaultConfig(guestOS string) Config {
	if guestOS == GuestWindows {
		return Config{
			Guest:     Guest{OS: GuestWindows, Firmware: FirmwareUEFI},
			CPUs:      4,
			MemoryMiB: 4096,
			DiskGiB:   64,
			Limits:    DefaultLimits,
		}
	}
	return Config{
		Guest:     Guest{OS: GuestLinux, Firmware: defaultLinuxFirmware()},
		CPUs:      2,
		MemoryMiB: 1024,
		DiskGiB:   12,
		Limits:    DefaultLimits,
	}
}

func (c *Config) Validate() error {
	return c.validate(false)
}

// validate with portable set skips the checks that depend on the host OS or
// on a Windows image alias registry in KARIBAKO_HOME.
func (c *Config) validate(portable bool) error {
	if c.Guest.OS == "" {
		c.Guest.OS = GuestLinux
	}
	switch c.Guest.OS {
	case GuestLinux:
		if c.Guest.ImageAlias != "" {
			return errors.New("image aliases require a Windows guest")
		}
		if _, err := c.Guest.LinuxImage(); err != nil {
			return err
		}
		if c.Guest.Firmware == "" {
			c.Guest.Firmware = defaultLinuxFirmware()
		}
		if hostArch == "arm64" && c.Guest.Firmware != FirmwareUEFI {
			return errors.New("arm64 Linux guests require uefi firmware")
		}
		if c.Guest.Firmware != FirmwareBIOS && c.Guest.Firmware != FirmwareUEFI {
			return fmt.Errorf("unsupported guest firmware %q (use bios or uefi)", c.Guest.Firmware)
		}
		if c.CPUs < 1 || c.CPUs > 32 || c.MemoryMiB < 512 || c.MemoryMiB > 65536 || c.DiskGiB < 2 || c.DiskGiB > 128 {
			return errors.New("resources require 1–32 vcpus, 512–65536 memory_mib, and 2–128 disk_gib")
		}
	case GuestWindows:
		if c.Guest.Distro != "" || c.Guest.URL != "" || c.Guest.Init != "" || c.Guest.Bootstrap != "" || c.Guest.ServiceSetup != "" {
			return errors.New("Linux image provisioning settings are only for Linux guests")
		}
		if hostOS != "windows" && !portable {
			return clierr.With(errors.New("Windows guest VMs are only supported on Windows hosts"), clierr.UnsupportedPlatform)
		}
		if portable && c.Guest.ImageAlias != "" {
			if c.Guest.Image != "" || c.Guest.SHA256 != "" {
				return errors.New("guest.image_alias cannot be combined with guest.image or guest.sha256")
			}
			if !windowsImageAlias.MatchString(c.Guest.ImageAlias) {
				return fmt.Errorf("invalid Windows image alias %q (use lowercase letters, numbers, and hyphens)", c.Guest.ImageAlias)
			}
		} else {
			if c.Guest.Image == "" || c.Guest.SHA256 == "" {
				return errors.New("Windows guests require guest.image and guest.sha256")
			}
			if strings.Contains(c.Guest.Image, "/") || !portablePath(c.Guest.Image) || !strings.HasSuffix(strings.ToLower(c.Guest.Image), ".qcow2") {
				return fmt.Errorf("invalid Windows base image filename %q (expected a .qcow2 filename in KARIBAKO_HOME/images)", c.Guest.Image)
			}
			if !sha256Hex.MatchString(c.Guest.SHA256) {
				return errors.New("Windows guest sha256 must be a 64-character hex digest")
			}
			c.Guest.SHA256 = strings.ToLower(c.Guest.SHA256)
		}
		if c.Guest.Firmware == "" {
			c.Guest.Firmware = FirmwareUEFI
		}
		if c.Guest.Firmware != FirmwareUEFI && c.Guest.Firmware != FirmwareBIOS {
			return fmt.Errorf("unsupported guest firmware %q (use uefi or bios)", c.Guest.Firmware)
		}
		if c.CPUs < 2 || c.CPUs > 32 || c.MemoryMiB < 2048 || c.MemoryMiB > 65536 || c.DiskGiB < 20 || c.DiskGiB > 128 {
			return errors.New("Windows guest resources require 2–32 vcpus, 2048–65536 memory_mib, and 20–128 disk_gib")
		}
	default:
		return fmt.Errorf("unsupported guest os %q (use linux or windows)", c.Guest.OS)
	}
	for _, service := range c.Services {
		if service.Kind == AndroidEmulator && c.Guest.OS != GuestLinux {
			return errors.New("Android emulator services require a Linux sandbox")
		}
	}
	for name, port := range c.Forwards {
		if !serviceName.MatchString(name) {
			return fmt.Errorf("invalid project forward name %q", name)
		}
		if port < 1 || port > 65535 {
			return fmt.Errorf("guest forward port for %q must be between 1 and 65535", name)
		}
	}
	return nil
}

// LinuxImage resolves validated Linux image settings without accessing the cache.
func (g *Guest) LinuxImage() (assets.LinuxImage, error) {
	custom := g.Image != "" || g.URL != "" || g.SHA256 != "" || g.Distro == "custom"
	var image assets.LinuxImage
	if custom {
		if (g.Distro != "" && g.Distro != "custom") || (g.Image == "") == (g.URL == "") || !sha256Hex.MatchString(g.SHA256) {
			return image, errors.New("custom Linux images require guest.sha256 and exactly one of guest.image or guest.url, without a curated distro")
		}
		if g.Image != "" && (strings.Contains(g.Image, "/") || !portablePath(g.Image) || !strings.HasSuffix(strings.ToLower(g.Image), ".qcow2")) {
			return image, fmt.Errorf("invalid Linux base image filename %q (expected a .qcow2 filename in KARIBAKO_HOME/images)", g.Image)
		}
		if g.URL != "" {
			u, err := url.Parse(g.URL)
			if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
				return image, errors.New("guest.url must be an HTTPS image URL without credentials or a fragment")
			}
		}
		g.Distro = "custom"
		g.SHA256 = strings.ToLower(g.SHA256)
		image = assets.CustomLinuxImage(g.Image, g.URL, g.SHA256)
	} else {
		if g.Distro == "" {
			g.Distro = "alpine"
		}
		var err error
		image, err = assets.LinuxPreset(g.Distro)
		if err != nil {
			return image, err
		}
	}
	initSystem := "systemd"
	if g.Distro == "alpine" {
		initSystem = "openrc"
	}
	if g.Init == "" {
		g.Init = initSystem
	}
	if (g.Init != "openrc" && g.Init != "systemd" && g.Init != "custom") || (!custom && g.Init != initSystem) {
		return image, fmt.Errorf("unsupported guest.init %q for %s", g.Init, g.Distro)
	}
	if (g.Init == "custom") != (strings.TrimSpace(g.ServiceSetup) != "") {
		return image, errors.New("guest.service_setup is required for guest.init = 'custom' and unavailable for other init systems")
	}
	return image, nil
}

type Service struct {
	Name           string         `toml:"name" json:"name"`
	Kind           string         `toml:"kind" json:"kind"`
	Port           int            `toml:"port" json:"port"`
	Methods        []string       `toml:"methods" json:"methods"`
	Endpoint       string         `toml:"-" json:"endpoint"`
	Image          string         `toml:"image" json:"image,omitempty"`
	Runtime        string         `toml:"runtime" json:"runtime,omitempty"`
	Device         string         `toml:"device_type" json:"device_type,omitempty"`
	Template       string         `toml:"-" json:"simulator_template,omitempty"`
	ExpiresAt      time.Time      `toml:"-" json:"expires_at,omitzero"`
	RequestBudget  *RequestBudget `toml:"-" json:"request_budget,omitempty"`
	AllowLinkLocal bool           `toml:"-" json:"allow_link_local,omitempty"`
}

const AndroidEmulator = "android-emulator"
const IOSSimulator = "ios-simulator"

var androidImage = regexp.MustCompile(`^system-images;android-[0-9]+(\.[0-9]+)?;[a-z][a-z0-9_]*;x86_64$`)
var iosRuntime = regexp.MustCompile(`^com\.apple\.CoreSimulator\.SimRuntime\.iOS-[0-9]+(-[0-9]+){0,2}$`)
var iosDevice = regexp.MustCompile(`^com\.apple\.CoreSimulator\.SimDeviceType\.[a-zA-Z0-9][a-zA-Z0-9-]{0,95}$`)
var iosTemplate = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var sshAlias = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

type grant struct {
	Service
	Repo          string `toml:"repo"`
	HostEndpoint  string `toml:"endpoint"`
	SSHHost       string `toml:"ssh_host"`
	TemplateID    string `toml:"simulator_template"`
	Expiry        string `toml:"expires_at,omitempty"`
	RequestLimit  int    `toml:"request_limit,omitempty"`
	RequestWindow string `toml:"request_window,omitempty"`
	// LinkLocal is host-only so a project manifest cannot opt itself in.
	LinkLocal bool `toml:"allow_link_local,omitempty"`
}

type hostGrants struct {
	Policy string  `toml:"policy,omitempty"`
	Grants []grant `toml:"grants"`
}

var validName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,47}$`)
var serviceName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
var validVersion = regexp.MustCompile(`^v?[0-9]+(\.[0-9]+){0,2}(-[A-Za-z0-9][A-Za-z0-9.-]*)?$`)

// PackPin identifies the exact recipe a project requests.
type PackPin struct {
	Name       string   `toml:"name" json:"name"`
	Version    string   `toml:"version" json:"version"`
	SHA256     string   `toml:"sha256" json:"sha256"`
	Components []string `toml:"components,omitempty" json:"components,omitempty"`
}

// PackSelection records the files and setup range chosen for a pinned pack.
type PackSelection struct {
	Recipe        PackPin  `json:"recipe"`
	Components    []string `json:"selected_components,omitempty"`
	Payloads      []File   `json:"payloads"`
	FirstSetup    int      `json:"first_setup_command,omitempty"`
	SetupCommands int      `json:"setup_commands"`
}

func (c Config) PackPins() []PackPin {
	pins := slices.Clone(c.manifest.Packs)
	for i := range pins {
		pins[i].SHA256 = strings.ToLower(pins[i].SHA256)
		pins[i].Components = slices.Clone(pins[i].Components)
	}
	return pins
}

type manifest struct {
	Forwards  map[string]int             `toml:"forwards"`
	Guest     Guest                      `toml:"guest"`
	Resources manifestResources          `toml:"resources"`
	Tasks     map[string]any             `toml:"tasks"`
	Profiles  map[string]manifestProfile `toml:"profiles"`
	Hooks     struct {
		Setup [][]string `toml:"setup"`
	} `toml:"hooks"`
	Services []Service       `toml:"services"`
	Packs    []PackPin       `toml:"packs"`
	Limits   WorkspaceLimits `toml:"limits"`
}

// RequestedServices returns the project declarations before applying host grants.
func (c Config) RequestedServices() []Service {
	return slices.Clone(c.manifest.Services)
}

// Load reads manifests without running commands or contacting services.
func Load(repo, home string) (Config, error) {
	return LoadFrom(repo, home, "")
}

// LoadFrom uses an explicit project manifest when source is nonempty.
// Services always use the checkout as their grant scope.
func LoadFrom(repo, home, source string) (Config, error) {
	return LoadForPlan(repo, home, source, "", nil)
}

// LoadProfile overlays the selected profile before resolving the project.
func LoadProfile(repo, home, source, profile string) (Config, error) {
	return LoadForProfilePlan(repo, home, source, "", profile, nil)
}

// LoadForPlan resolves pack variants for the selected guest OS. An empty OS
// uses the manifest default. When report is set, pack issues are collected for
// offline checks without opening payload files.
func LoadForPlan(repo, home, source, guestOS string, report func(error)) (Config, error) {
	return LoadForProfilePlan(repo, home, source, guestOS, "", report)
}

// LoadForProfilePlan applies a profile and resolves packs for the selected guest OS.
func LoadForProfilePlan(repo, home, source, guestOS, profile string, report func(error)) (Config, error) {
	cfg := DefaultConfig(GuestLinux)
	if repo != "" {
		abs, err := filepath.Abs(repo)
		if err != nil {
			return Config{}, err
		}
		repo, err = filepath.EvalSymlinks(abs)
		if err != nil {
			return Config{}, err
		}
	}
	explicit := source != ""
	if !explicit {
		if repo == "" {
			if profile != "" {
				return Config{}, fmt.Errorf("project profile %q requires a project manifest", profile)
			}
			return cfg, nil
		}
		source = filepath.Join(repo, "karibako.toml")
	} else {
		abs, err := filepath.Abs(source)
		if err != nil {
			return Config{}, fmt.Errorf("--config %q: %w", source, err)
		}
		source = abs
	}
	var project manifest
	err := readManifest(filepath.Dir(source), filepath.Base(source), "", &project)
	if !explicit && errors.Is(err, os.ErrNotExist) {
		if profile != "" {
			return Config{}, fmt.Errorf("project profile %q requires a project manifest", profile)
		}
		return cfg, nil
	}
	if err != nil {
		if explicit {
			return Config{}, fmt.Errorf("--config %q: %w", source, err)
		}
		return Config{}, err
	}
	manifestOS := project.Guest.OS
	if manifestOS == "" {
		manifestOS = GuestLinux
	}
	cfg = DefaultConfig(manifestOS)
	cfg.Source = source
	cfg.manifest = project
	cfg.Forwards = project.Forwards
	cfg.Guest = project.Guest
	if cfg.Guest.OS == "" {
		cfg.Guest.OS = GuestLinux
	}
	if cfg.Limits, err = resolveLimits(home, project.Limits); err != nil {
		return Config{}, err
	}
	tasks, err := cfg.applyProfile(project, profile)
	if err != nil {
		return Config{}, err
	}
	if err := cfg.Guest.ResolveWindowsImage(home, repo); err != nil {
		return Config{}, err
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	cfg.Tasks, cfg.TaskOptions, err = parseTasks(tasks)
	if err != nil {
		return Config{}, err
	}
	if guestOS == "" {
		guestOS = cfg.Guest.OS
	}
	if err := resolvePacks(home, project.Packs, &cfg, guestOS, report); err != nil {
		return Config{}, err
	}
	cfg.Hooks = append(cfg.Hooks, project.Hooks.Setup...)
	for i, argv := range cfg.Hooks {
		if !validArgv(argv) {
			return Config{}, fmt.Errorf("invalid argv for guest setup hook %d", i+1)
		}
	}
	if len(project.Services) > 0 {
		cfg.Services, err = resolveServices(repo, home, slices.Clone(project.Services))
		if err != nil {
			return Config{}, err
		}
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func validArgv(argv []string) bool {
	return len(argv) > 0 && argv[0] != "" && !slices.ContainsFunc(argv, func(s string) bool { return strings.ContainsRune(s, 0) })
}

func readManifest(dir, name, digest string, v any) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return readManifestAt(root, name, digest, v)
}

func readManifestAt(root *os.Root, name, digest string, v any) error {
	data, err := readManifestDataAt(root, name)
	if err != nil {
		return err
	}
	return decodeManifest(name, data, digest, v)
}

func readManifestDataAt(root *os.Root, name string) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file", name)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, fmt.Errorf("%s must remain the same regular file while opening", name)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxManifestBytes+1))
	if err == nil && len(data) > MaxManifestBytes {
		err = fmt.Errorf("%s exceeds %d bytes", name, MaxManifestBytes)
	}
	return data, err
}

const MaxManifestBytes = 256 << 10

func decodeManifest(name string, data []byte, digest string, v any) error {
	if len(data) > MaxManifestBytes {
		return fmt.Errorf("%s exceeds %d bytes", name, MaxManifestBytes)
	}
	if digest != "" && !strings.EqualFold(fmt.Sprintf("%x", sha256.Sum256(data)), digest) {
		return fmt.Errorf("SHA-256 mismatch for installed %s", name)
	}
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(v); err != nil {
		return fmt.Errorf("read %s: %w", name, err)
	}
	return nil
}

func resolveServices(repo, home string, requests []Service) ([]Service, error) {
	if repo == "" {
		return nil, errors.New("project services require --repo to match a checkout-scoped host grant")
	}
	if home == "" {
		return nil, errors.New("project services need host grants in KARIBAKO_HOME/config.toml")
	}
	hostDir, err := filepath.Abs(home)
	if err != nil {
		return nil, err
	}
	hostDir, err = filepath.EvalSymlinks(hostDir)
	if err != nil {
		return nil, err
	}
	if rel, err := filepath.Rel(repo, hostDir); err == nil && filepath.IsLocal(rel) {
		return nil, errors.New("host grants must be stored outside the checkout")
	}
	var host hostGrants
	if err := readManifest(hostDir, "config.toml", "", &host); err != nil {
		return nil, fmt.Errorf("project services need host grants: %w", err)
	}
	checkout, err := os.Stat(repo)
	if err != nil {
		return nil, err
	}
	allowed := make(map[string]locatedGrant)
	candidates := make(map[string][]locatedGrant)
	for i, g := range host.Grants {
		if !filepath.IsAbs(g.Repo) {
			return nil, errors.New("host grant repo must be an absolute canonical path")
		}
		granted, err := os.Stat(g.Repo)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("resolve host grant checkout %s: %w", g.Repo, err)
		}
		candidate := locatedGrant{grant: g, entry: i + 1, checkoutMatches: err == nil && os.SameFile(checkout, granted)}
		if !candidate.checkoutMatches {
			candidates[g.Name] = append(candidates[g.Name], candidate)
			continue
		}
		if _, exists := allowed[g.Name]; exists {
			return nil, fmt.Errorf("duplicate grant for %q", g.Name)
		}
		allowed[g.Name] = candidate
	}
	names := make(map[string]bool)
	ports := make(map[int]bool)
	hasAndroid, hasIOS := false, false
	for i := range requests {
		s := &requests[i]
		if !serviceName.MatchString(s.Name) || s.Port < 1024 || s.Port > 65535 || names[s.Name] || ports[s.Port] {
			return nil, fmt.Errorf("invalid or conflicting guest service %q on port %d", s.Name, s.Port)
		}
		names[s.Name], ports[s.Port] = true, true
		g, ok := allowed[s.Name]
		if !ok {
			return nil, grantMismatch(filepath.Join(hostDir, "config.toml"), *s, candidates[s.Name])
		}
		if differences := g.differences(*s); len(differences) != 0 {
			return nil, grantMismatch(filepath.Join(hostDir, "config.toml"), *s, []locatedGrant{g})
		}
		if s.Kind == IOSSimulator {
			if hasIOS {
				return nil, errors.New("declare one iOS simulator with an iOS runtime and device type and omit image, endpoint and methods")
			}
			hasIOS = true
		}
		if s.Kind == AndroidEmulator {
			if hasAndroid {
				return nil, errors.New("declare one Android emulator with an x86_64 SDK image and omit endpoint and methods")
			}
			hasAndroid = true
		}
		if err := bindService(s, g.grant); err != nil {
			return nil, err
		}
	}
	return requests, nil
}

func bindService(s *Service, g grant) error {
	expiresAt, err := grantExpiry(g.Expiry)
	if err != nil {
		return err
	}
	s.ExpiresAt = expiresAt
	budget, err := resolveRequestBudget(g.RequestLimit, g.RequestWindow)
	if err != nil {
		return err
	}
	s.RequestBudget = budget
	if s.Kind == IOSSimulator {
		if !iosRuntime.MatchString(s.Runtime) || !iosDevice.MatchString(s.Device) ||
			s.Image != "" || g.HostEndpoint != "" || len(g.Methods) != 0 || len(s.Methods) != 0 {
			return errors.New("declare one iOS simulator with an iOS runtime and device type and omit image, endpoint and methods")
		}
		if (g.SSHHost == "" && hostOS != "darwin") || (g.SSHHost != "" && !sshAlias.MatchString(g.SSHHost)) {
			return errors.New("iOS Simulator requires a macOS host or a valid host-granted ssh_host alias")
		}
		s.Endpoint = g.SSHHost
		if g.TemplateID != "" && !iosTemplate.MatchString(g.TemplateID) {
			return errors.New("simulator_template must be a simulator UUID")
		}
		s.Template = g.TemplateID
		return nil
	}
	if s.Runtime != "" || s.Device != "" || g.SSHHost != "" || g.TemplateID != "" {
		return errors.New("runtime, device_type, ssh_host and simulator_template are only supported for iOS simulators")
	}
	if s.Kind == AndroidEmulator {
		if hostArch != "amd64" || (hostOS != "windows" && hostOS != "linux") {
			return errors.New("Android emulators require an x64 Windows or Linux host")
		}
		if !androidImage.MatchString(s.Image) || g.HostEndpoint != "" || len(g.Methods) != 0 || len(s.Methods) != 0 {
			return errors.New("declare one Android emulator with an x86_64 SDK image and omit endpoint and methods")
		}
		return nil
	}
	if s.Image != "" {
		return errors.New("image is only supported for Android emulators")
	}
	if len(s.Methods) == 0 {
		return fmt.Errorf("service %q needs explicit methods", s.Name)
	}
	effective := broker.Grant{Name: s.Name, Kind: s.Kind, Endpoint: g.HostEndpoint, Methods: s.Methods, AllowLinkLocal: g.LinkLocal}
	if err := effective.Validate(); err != nil {
		return fmt.Errorf("service %q: %w", s.Name, err)
	}
	s.Endpoint, s.AllowLinkLocal = g.HostEndpoint, g.LinkLocal
	return nil
}

func grantExpiry(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil || t.IsZero() || (!strings.HasSuffix(value, "Z") && !strings.HasSuffix(value, "+00:00")) {
		return time.Time{}, errors.New("host grant expires_at must be UTC in RFC3339 format, for example 2031-01-02T15:04:05Z")
	}
	return t.UTC(), nil
}
