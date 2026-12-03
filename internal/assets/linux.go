package assets

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// LinuxImage describes a host-native Linux base image.
type LinuxImage struct {
	Filename   string
	URL        string
	Digest     string
	Local      string
	Libc       string
	GitVersion string
}

func LinuxPreset(distro string) (LinuxImage, error) {
	arch := runtime.GOARCH
	switch distro {
	case "", "alpine":
		return LinuxImage{Filename: BaseFilename, URL: BaseURL, Digest: BaseSHA512, Libc: "musl", GitVersion: "2.52.1"}, nil
	case "ubuntu":
		digest := "04e8f2461a16a44e78a370284471f29616cdd9baf1893df25807b71f985b6c94"
		if arch == "arm64" {
			digest = "50e24e1fb79e89116e939d90aa7738f7af48c442fa1bc2510131e0b39c50348e"
		}
		return LinuxImage{
			Filename: "ubuntu-24.04-20261017-" + arch + ".qcow2",
			Libc:     "glibc", GitVersion: "2.43.0",
			URL:    "https://cloud-images.ubuntu.com/releases/noble/release-20261017/ubuntu-24.04-server-cloudimg-" + arch + ".img",
			Digest: digest,
		}, nil
	case "debian":
		digest := "2be00f35e3004397f884aa62727c6e5821a4e1977ea11fd6d981b9478c9b33244251fa9fed664b2801407757459ec6f34f48b677c602adb84facbb0b243e6159"
		if arch == "arm64" {
			digest = "8095e88de3058b700bca903c4df036c4c428a56ba560f4bebfe3f66a914367f294d6d59d74801b5533aeddb653f940892d172631054339ac871fbcaa830e5a19"
		}
		filename := "debian-12-generic-" + arch + "-20261130-2678.qcow2"
		return LinuxImage{
			Filename: filename, Digest: digest, Libc: "glibc", GitVersion: "2.39.5",
			URL: "https://cloud.debian.org/images/cloud/bookworm/20261130-2678/" + filename,
		}, nil
	default:
		return LinuxImage{}, fmt.Errorf("unsupported Linux distro %q (use alpine, ubuntu, debian, or a custom image)", distro)
	}
}

func CustomLinuxImage(filename, url, sum string) LinuxImage {
	return LinuxImage{Filename: "linux-" + sum + ".qcow2", URL: url, Digest: sum, Local: filename}
}

func (i LinuxImage) Ensure(home string, offline bool) (string, error) {
	if i.Filename == BaseFilename {
		return EnsureBase(home, offline)
	}
	path, err := cache(home, i.Filename, i.URL, i.Digest, i.limit(), offline, i.Local)
	return path, classifyMissingBase(err)
}

// Verify checks a local file against the pinned image digest and size limit.
func (i LinuxImage) Verify(path string) error {
	return verifyFile(path, i.Digest, i.limit())
}

// CopyVerified copies a cached preset while checking its exact upstream digest.
func (i LinuxImage) CopyVerified(home string, dst io.Writer) error {
	file, err := openImageFile(home, i.Filename)
	if err != nil {
		return err
	}
	defer file.Close()
	return verifyStream(file, dst, i.Digest, i.limit())
}

// CheckOffline checks the verified cache or a named local source without
// creating the cached copy that Ensure would make.
func (i LinuxImage) CheckOffline(home string) error {
	_, err := cache(home, i.Filename, i.URL, i.Digest, i.limit(), true, "")
	if i.Local == "" || (!errors.Is(err, os.ErrNotExist) && !errors.Is(err, errInvalidImage)) {
		return classifyMissingBase(err)
	}
	f, err := openImageFile(home, i.Local)
	if err != nil {
		return fmt.Errorf("local base image %s (expected SHA-256 %s): %w", i.Local, i.Digest, err)
	}
	defer f.Close()
	if err := verifyStream(f, io.Discard, i.Digest, i.limit()); err != nil {
		return fmt.Errorf("local base image %s (expected SHA-256 %s): %w", i.Local, i.Digest, err)
	}
	return nil
}

func (i LinuxImage) limit() int64 {
	if i.Filename == BaseFilename {
		return baseLimit
	}
	return 32 << 30
}

//go:embed debian-debs.sha256
var debianPackages string

type DebianPackage struct {
	Filename, URL, Digest string
}

func DebianPackages() []DebianPackage {
	var packages []DebianPackage
	for _, line := range strings.Split(strings.TrimSpace(debianPackages), "\n") {
		sum, url, _ := strings.Cut(strings.TrimSpace(line), " ")
		filename := path.Base(url)
		if strings.HasSuffix(filename, "_all.deb") || strings.HasSuffix(filename, "_"+runtime.GOARCH+".deb") {
			packages = append(packages, DebianPackage{filename, url, sum})
		}
	}
	return packages
}

func (p DebianPackage) Verify(file string) error {
	return verifyFile(file, p.Digest, 64<<20)
}

func (p DebianPackage) CopyVerified(home string, dst io.Writer) error {
	file, err := os.Open(filepath.Join(home, "images", p.Filename))
	if err != nil {
		return err
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return errors.New("expected a cached regular Debian package")
	}
	return verifyStream(file, dst, p.Digest, 64<<20)
}

func EnsureDebianPackages(home string, offline bool) ([]string, error) {
	var packages []string
	var problems []error
	for _, pkg := range DebianPackages() {
		file, err := cache(home, pkg.Filename, pkg.URL, pkg.Digest, 64<<20, offline, "")
		if err != nil {
			err = fmt.Errorf("Debian offline package %s: %w", pkg.Filename, err)
			if !offline {
				return nil, err
			}
			problems = append(problems, err)
			continue
		}
		packages = append(packages, file)
	}
	return packages, errors.Join(problems...)
}
