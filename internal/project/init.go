package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

// InitManifest publishes a validated project manifest without replacing an existing file.
func InitManifest(dir string, guest Guest, name string, argv []string) (string, error) {
	if !validName.MatchString(name) || !validArgv(argv) {
		return "", errors.New("init requires a valid task name and a nonempty command")
	}
	config := DefaultConfig(guest.OS)
	config.Guest = guest
	if err := config.Validate(); err != nil {
		return "", err
	}
	settings := struct {
		OS       string `toml:"os"`
		Distro   string `toml:"distro,omitempty"`
		Image    string `toml:"image,omitempty"`
		SHA256   string `toml:"sha256,omitempty"`
		Firmware string `toml:"firmware,omitempty"`
	}{config.Guest.OS, guest.Distro, guest.Image, config.Guest.SHA256, guest.Firmware}
	data, err := toml.Marshal(map[string]any{
		"guest": settings,
		"tasks": map[string][]string{name: argv},
	})
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	// Keep validation and writes out of the final path. Linking prevents a
	// concurrent initializer or editor from losing an existing manifest.
	stage, err := os.CreateTemp(dir, ".karibako-init-")
	if err != nil {
		return "", err
	}
	tempName := filepath.Base(stage.Name())
	defer root.Remove(tempName)
	_, err = stage.Write(data)
	if err == nil {
		err = stage.Sync()
	}
	if err := errors.Join(err, stage.Close()); err != nil {
		return "", err
	}
	const file = "karibako.toml"
	if err := root.Link(tempName, file); err != nil {
		return "", fmt.Errorf("create %s: %w", file, err)
	}
	return filepath.Join(dir, file), nil
}
