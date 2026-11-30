// Package project resolves guest configuration and explicit, checkout-scoped host grants.
package project

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/junzhengca/karibako/internal/broker"
	"github.com/pelletier/go-toml/v2"
)

type Config struct {
	CPUs      int                 `json:"vcpus"`
	MemoryMiB int                 `json:"memory_mib"`
	DiskGiB   int                 `json:"disk_gib"`
	Tasks     map[string][]string `json:"tasks,omitempty"`
	Hooks     [][]string          `json:"hooks,omitempty"`
	Services  []Service           `json:"services,omitempty"`
}

type Service struct {
	Name     string   `toml:"name" json:"name"`
	Kind     string   `toml:"kind" json:"kind"`
	Port     int      `toml:"port" json:"port"`
	Methods  []string `toml:"methods" json:"methods"`
	Endpoint string   `toml:"-" json:"endpoint"`
}

type grant struct {
	Service
	Repo         string `toml:"repo"`
	HostEndpoint string `toml:"endpoint"`
}

var validName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,47}$`)
var validVersion = regexp.MustCompile(`^v?[0-9]+(\.[0-9]+){0,2}(-[A-Za-z0-9][A-Za-z0-9.-]*)?$`)

type pack struct {
	Name    string `toml:"name"`
	Version string `toml:"version"`
	SHA256  string `toml:"sha256"`
}

// Load reads manifests without running commands or contacting services.
func Load(repo, home string) (Config, error) {
	cfg := Config{CPUs: 2, MemoryMiB: 1024, DiskGiB: 12}
	if repo == "" {
		return cfg, nil
	}
	abs, err := filepath.Abs(repo)
	if err != nil {
		return Config{}, err
	}
	repo, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return Config{}, err
	}
	var project struct {
		Resources struct {
			CPUs      int `toml:"vcpus"`
			MemoryMiB int `toml:"memory_mib"`
			DiskGiB   int `toml:"disk_gib"`
		} `toml:"resources"`
		Tasks map[string][]string `toml:"tasks"`
		Hooks struct {
			Setup [][]string `toml:"setup"`
		} `toml:"hooks"`
		Services []Service `toml:"services"`
		Packs    []pack    `toml:"packs"`
	}
	project.Resources.CPUs, project.Resources.MemoryMiB, project.Resources.DiskGiB = cfg.CPUs, cfg.MemoryMiB, cfg.DiskGiB
	err = readManifest(repo, "karibako.toml", "", &project)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return Config{}, err
	}
	cfg.CPUs, cfg.MemoryMiB, cfg.DiskGiB = project.Resources.CPUs, project.Resources.MemoryMiB, project.Resources.DiskGiB
	if cfg.CPUs < 1 || cfg.CPUs > 32 || cfg.MemoryMiB < 512 || cfg.MemoryMiB > 65536 || cfg.DiskGiB < 2 || cfg.DiskGiB > 128 {
		return Config{}, errors.New("resources require 1–32 vcpus, 512–65536 memory_mib, and 2–128 disk_gib")
	}
	cfg.Tasks = project.Tasks
	for _, p := range project.Packs {
		if home == "" || !validName.MatchString(p.Name) || !validVersion.MatchString(p.Version) || len(p.SHA256) != 64 {
			return Config{}, fmt.Errorf("invalid installed pack %q version %q (name, version and SHA-256 required)", p.Name, p.Version)
		}
		var recipe struct {
			Setup [][]string `toml:"setup"`
		}
		name := filepath.Join("packs", p.Name, p.Version, "pack.toml")
		if err := readManifest(home, name, p.SHA256, &recipe); err != nil {
			return Config{}, err
		}
		cfg.Hooks = append(cfg.Hooks, recipe.Setup...)
	}
	cfg.Hooks = append(cfg.Hooks, project.Hooks.Setup...)
	for name, argv := range cfg.Tasks {
		if !validName.MatchString(name) || !validArgv(argv) {
			return Config{}, fmt.Errorf("invalid guest task %q", name)
		}
	}
	for i, argv := range cfg.Hooks {
		if !validArgv(argv) {
			return Config{}, fmt.Errorf("invalid argv for guest setup hook %d", i+1)
		}
	}
	if len(project.Services) > 0 {
		cfg.Services, err = resolveServices(repo, home, project.Services)
		if err != nil {
			return Config{}, err
		}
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
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s must be a regular file", name)
	}
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	const limit = 256 << 10
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return err
	}
	if len(data) > limit {
		return fmt.Errorf("%s exceeds %d bytes", name, limit)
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
	var host struct {
		Grants []grant `toml:"grants"`
	}
	if err := readManifest(hostDir, "config.toml", "", &host); err != nil {
		return nil, fmt.Errorf("project services need host grants: %w", err)
	}
	checkout, err := os.Stat(repo)
	if err != nil {
		return nil, err
	}
	allowed := make(map[string]grant)
	for _, g := range host.Grants {
		if !filepath.IsAbs(g.Repo) {
			return nil, errors.New("host grant repo must be an absolute canonical path")
		}
		granted, err := os.Stat(g.Repo)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("resolve host grant checkout %s: %w", g.Repo, err)
		}
		if !os.SameFile(checkout, granted) {
			continue
		}
		if _, exists := allowed[g.Name]; exists {
			return nil, fmt.Errorf("duplicate grant for %q", g.Name)
		}
		allowed[g.Name] = g
	}
	names := make(map[string]bool)
	ports := make(map[int]bool)
	for i := range requests {
		s := &requests[i]
		if s.Port < 1024 || s.Port > 65535 || names[s.Name] || ports[s.Port] {
			return nil, fmt.Errorf("invalid or conflicting guest service %q on port %d", s.Name, s.Port)
		}
		names[s.Name], ports[s.Port] = true, true
		g, ok := allowed[s.Name]
		if !ok || g.Kind != s.Kind || g.Port != s.Port {
			return nil, fmt.Errorf("no matching host grant for service %q on port %d", s.Name, s.Port)
		}
		if len(s.Methods) == 0 {
			return nil, fmt.Errorf("service %q needs explicit methods", s.Name)
		}
		for _, method := range s.Methods {
			if !slices.Contains(g.Methods, method) {
				return nil, fmt.Errorf("method %q is unavailable for service %q", method, s.Name)
			}
		}
		effective := broker.Grant{Name: s.Name, Kind: s.Kind, Endpoint: g.HostEndpoint, Methods: s.Methods}
		if err := effective.Validate(); err != nil {
			return nil, fmt.Errorf("service %q: %w", s.Name, err)
		}
		s.Endpoint = g.HostEndpoint
	}
	return requests, nil
}
