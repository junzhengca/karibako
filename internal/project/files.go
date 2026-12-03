package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const MaxPackFiles = 256
const MaxPackBytes int64 = 128 << 20

var sha256Hex = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
var windowsDevice = regexp.MustCompile(`(?i)^(CON|PRN|AUX|NUL|CONIN\$|CONOUT\$|COM[1-9¹²³]|LPT[1-9¹²³])(\..*)?$`)

type File struct {
	Source              string `json:"-"`
	Target              string `json:"target"`
	SHA256              string `json:"sha256"`
	Executable          bool   `json:"executable"`
	home, plannedTarget string
}

type packRecipe struct {
	Requires   *packRequirements        `toml:"requires,omitempty"`
	Variants   []packVariant            `toml:"variants,omitempty"`
	Components map[string]packComponent `toml:"components,omitempty"`
	Disk       *PackDiskBudget          `toml:"disk,omitempty"`
	Setup      [][]string               `toml:"setup,omitempty"`
	Files      []packFile               `toml:"files"`
}

type packFile struct {
	Path       string `toml:"path"`
	SHA256     string `toml:"sha256"`
	Executable bool   `toml:"executable"`
}

func resolvePacks(home string, requested []PackPin, cfg *Config, guestOS string, report func(error)) error {
	if len(requested) == 0 {
		return nil
	}
	if home == "" {
		return errors.New("installed packs require a Karibako home")
	}
	absolute, err := filepath.Abs(home)
	if err != nil {
		return err
	}
	home, err = filepath.EvalSymlinks(absolute)
	if err != nil {
		return err
	}
	seen := make(map[string]bool)
	remaining := MaxPackBytes
	for _, p := range requested {
		recipe, err := loadPackRecipe(home, p)
		if err != nil {
			if report == nil {
				return err
			}
			report(err)
			continue
		}
		files, components, err := recipe.selectPayloads(guestOS, hostArch, p.Components)
		if err == nil {
			err = recipe.validateDiskBudget()
		}
		if err != nil {
			err = fmt.Errorf("pack %s/%s: %w", p.Name, p.Version, err)
			if report == nil {
				return err
			}
			report(err)
			continue
		}
		if len(files) > MaxPackFiles-len(cfg.Files) {
			err := fmt.Errorf("installed packs exceed %d files", MaxPackFiles)
			if report == nil {
				return err
			}
			report(err)
			continue
		}
		firstFile := len(cfg.Files)
		for _, entry := range files {
			if !portablePath(entry.Path) || !sha256Hex.MatchString(entry.SHA256) {
				err := fmt.Errorf("invalid file path or SHA-256 in pack %s: %q", p.Name, entry.Path)
				if report == nil {
					return err
				}
				report(err)
				continue
			}
			target := p.Name + "/" + p.Version + "/" + entry.Path
			key := strings.ToLower(target)
			if seen[key] {
				err := fmt.Errorf("duplicate pack file path %q", target)
				if report == nil {
					return err
				}
				report(err)
				continue
			}
			seen[key] = true
			f := File{Source: filepath.Join(home, "packs", filepath.FromSlash(target)), Target: target,
				SHA256: strings.ToLower(entry.SHA256), Executable: entry.Executable, home: home, plannedTarget: target}
			if report == nil {
				source, err := f.OpenSource()
				if err != nil {
					return err
				}
				info, err := source.Stat()
				source.Close()
				if err != nil {
					return err
				}
				if info.Size() > remaining {
					return errors.New("installed pack files exceed 128 MiB")
				}
				remaining -= info.Size()
			}
			cfg.Files = append(cfg.Files, f)
		}
		if len(components) != 0 {
			if cfg.PackComponents == nil {
				cfg.PackComponents = make(map[string][]string)
			}
			cfg.PackComponents[p.Name+"/"+p.Version] = components
		}
		if recipe.Requires != nil {
			cfg.packRequirements = append(cfg.packRequirements, resolvedPackRequirements{
				name: p.Name + "/" + p.Version, requirements: *recipe.Requires,
			})
		}
		if recipe.Disk != nil && recipe.Disk.RequiredBytes() != 0 {
			if cfg.PackDisk == nil {
				cfg.PackDisk = make(map[int]PackDiskBudget)
			}
			budget := *recipe.Disk
			budget.Pack = p.Name + "/" + p.Version
			cfg.PackDisk[len(cfg.Hooks)] = budget
		}
		p.SHA256 = strings.ToLower(p.SHA256)
		selection := PackSelection{
			Recipe: p, Components: components, Payloads: cfg.Files[firstFile:], SetupCommands: len(recipe.Setup),
		}
		if selection.SetupCommands > 0 {
			selection.FirstSetup = len(cfg.Hooks) + 1
		}
		cfg.PackSelections = append(cfg.PackSelections, selection)
		cfg.Hooks = append(cfg.Hooks, recipe.Setup...)
	}
	return nil
}

func loadPackRecipe(home string, p PackPin) (recipe packRecipe, err error) {
	if !validName.MatchString(p.Name) || !validVersion.MatchString(p.Version) || !sha256Hex.MatchString(p.SHA256) {
		return recipe, fmt.Errorf("invalid installed pack %q version %q (name, version and SHA-256 required)", p.Name, p.Version)
	}
	defer func() {
		if err != nil {
			err = fmt.Errorf("pack %s/%s/pack.toml (expected SHA-256 %s): %w", p.Name, p.Version, p.SHA256, err)
		}
	}()
	root, err := packRoot(home, p.Name, p.Version)
	if err != nil {
		return recipe, err
	}
	defer root.Close()
	err = readManifestAt(root, "pack.toml", p.SHA256, &recipe)
	return recipe, err
}

func portablePath(name string) bool {
	if name == "." || !fs.ValidPath(name) || len(name) > 4096 || strings.ContainsAny(name, `\:*?"<>|`) {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if len(part) > 255 || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || windowsDevice.MatchString(part) ||
			strings.ContainsFunc(part, func(r rune) bool { return r < 32 }) {
			return false
		}
	}
	return true
}

// OpenSource reopens a regular file in its original pack. The sender must verify
// SHA256 over the bytes it transfers and enforce MaxPackBytes during the read.
func (f File) OpenSource() (*os.File, error) {
	if f.home == "" || f.plannedTarget != f.Target || f.Source != filepath.Join(f.home, "packs", filepath.FromSlash(f.plannedTarget)) {
		return nil, errors.New("pack file differs from its resolved source")
	}
	parts := strings.SplitN(f.plannedTarget, "/", 3)
	root, err := packRoot(f.home, parts[0], parts[1])
	if err != nil {
		return nil, err
	}
	defer root.Close()
	name := filepath.FromSlash(parts[2])
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("pack file %s must be a regular file", f.Target)
	}
	source, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	info, err = source.Stat()
	if err != nil || !info.Mode().IsRegular() {
		source.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("pack file %s must be a regular file", f.Target)
	}
	return source, nil
}

// Opening one directory at a time prevents a linked pack directory from
// selecting files in a sibling pack or elsewhere under the user's home.
func packRoot(home, name, version string) (*os.Root, error) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	for _, dir := range []string{"packs", name, version} {
		info, err := root.Lstat(dir)
		if err != nil || !info.IsDir() {
			root.Close()
			if err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("invalid installed pack directory %s", dir)
		}
		next, err := root.OpenRoot(dir)
		root.Close()
		if err != nil {
			return nil, err
		}
		root = next
	}
	return root, nil
}
