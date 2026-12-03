package seed

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kdomanski/iso9660"
	"golang.org/x/crypto/ssh"
)

//go:embed user-data.sh
var userData []byte

// Create writes a fresh VM's NoCloud ISO, SSH identity, and host key pin.
// The signed Alpine packages in apks.sha256 live beside guestBridge in apks/.
type Services struct {
	Token      string         `json:"token,omitempty"`
	Ports      map[string]int `json:"ports,omitempty"`
	Android    string         `json:"android,omitempty"`
	IOS        string         `json:"ios,omitempty"`
	AndroidKey []byte         `json:"-"`
}

func Create(dir, guestBridge string, services ...Services) error {
	return create(dir, guestBridge, apkManifest, services...)
}

func create(dir, guestBridge, manifest string, services ...Services) (err error) {
	return createLinux(dir, guestBridge, filepath.Dir(guestBridge), manifest, "openrc", "", "", nil, services...)
}

func CreateLinux(dir, guestBridge, home, distro, initSystem, bootstrap, serviceSetup string, packages []string, services Services) error {
	manifest := ""
	bundle := filepath.Dir(guestBridge)
	if distro == "alpine" {
		manifest = apkManifest
		var err error
		bundle, err = AlpinePackageBundle(bundle, home)
		if err != nil {
			return err
		}
	}
	return createLinux(dir, guestBridge, bundle, manifest, initSystem, bootstrap, serviceSetup, packages, services)
}

func createLinux(dir, guestBridge, bundle, manifest, initSystem, bootstrap, serviceSetup string, packages []string, services ...Services) (err error) {
	writer, err := iso9660.NewWriter()
	if err != nil {
		return err
	}
	defer writer.Cleanup()
	var bindings Services
	if len(services) > 0 {
		bindings = services[0]
	}
	data, err := json.Marshal(bindings)
	if err != nil {
		return err
	}
	if err = writer.AddFile(bytes.NewReader(data), "services"); err != nil {
		return err
	}
	if len(bindings.AndroidKey) > 0 {
		if err = writer.AddFile(bytes.NewReader(bindings.AndroidKey), "android-adbkey"); err != nil {
			return err
		}
	}
	clientPriv, clientPub, err := keyPair()
	if err != nil {
		return err
	}
	hostPriv, hostPub, err := keyPair()
	if err != nil {
		return err
	}
	metadata := fmt.Sprintf("instance-id: kb-%x\nlocal-hostname: karibako\n", sha256.Sum256(hostPub))
	if initSystem == "openrc" {
		metadata += "network-interfaces: |\n  auto lo\n  iface lo inet loopback\n"
	} else if err = writer.AddFile(strings.NewReader("config: disabled\n"), "network-config"); err != nil {
		return err
	}
	files := map[string][]byte{
		"user-data": bytes.ReplaceAll(userData, []byte("\r\n"), []byte("\n")),
		"meta-data": []byte(metadata), "hostkey": hostPriv, "authorized": clientPub,
		"init": []byte(initSystem),
	}
	if bootstrap != "" {
		files["bootstrap"] = []byte(strings.ReplaceAll(bootstrap, "\r\n", "\n"))
	}
	if serviceSetup != "" {
		files["service-setup"] = []byte(strings.ReplaceAll(serviceSetup, "\r\n", "\n"))
	}
	for name, data := range files {
		if err = writer.AddFile(bytes.NewReader(data), name); err != nil {
			return err
		}
	}
	for i, file := range packages {
		if err = writer.AddLocalFile(file, fmt.Sprintf("debs/pkg%d.deb", i)); err != nil {
			return err
		}
	}
	if err = writer.AddLocalFile(guestBridge, "guestbridge"); err != nil {
		return err
	}
	if err = readAlpinePackages(bundle, manifest, func(i int, _ string, data []byte) error {
		// Short aliases preserve the extension under ISO9660 filename mangling.
		return writer.AddFile(bytes.NewReader(data), fmt.Sprintf("apks/pkg%d.apk", i))
	}); err != nil {
		return err
	}
	var created []string
	defer func() {
		if err != nil {
			for _, path := range created {
				_ = os.Remove(path)
			}
		}
	}()
	for _, file := range []struct {
		name string
		data []byte
	}{
		{"identity", clientPriv}, {"known_hosts", append([]byte("karibako "), hostPub...)}, {"seed.iso", nil},
	} {
		path := filepath.Join(dir, file.name)
		f, e := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		created = append(created, path)
		if file.data == nil {
			e = writer.WriteTo(f, "CIDATA")
		} else {
			_, e = f.Write(file.data)
		}
		closeErr := f.Close()
		if e != nil {
			return e
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func keyPair() (private, public []byte, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, "karibako")
	if err != nil {
		return nil, nil, err
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(block), ssh.MarshalAuthorizedKey(key), nil
}

// CheckAlpinePackages checks the same offline APKs used during seed creation.
func CheckAlpinePackages(bundle string) error {
	return readAlpinePackages(bundle, apkManifest, nil)
}

// AlpinePackageBundle selects the installed package directory or the home cache
// populated by an imported kit. Only a complete verified set is selected.
func AlpinePackageBundle(installed, home string) (string, error) {
	err := CheckAlpinePackages(installed)
	if err == nil {
		return installed, nil
	}
	if CheckAlpinePackages(home) == nil {
		return home, nil
	}
	return "", err
}

func AlpinePackageNames() []string {
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(apkManifest), "\n") {
		if fields := strings.Fields(line); len(fields) == 2 {
			names = append(names, fields[1])
		}
	}
	return names
}

func ReadAlpinePackages(bundle string, add func(string, []byte) error) error {
	return readAlpinePackages(bundle, apkManifest, func(_ int, name string, data []byte) error {
		return add(name, data)
	})
}

func readAlpinePackages(bundle, manifest string, add func(int, string, []byte) error) error {
	if manifest == "" {
		return nil
	}
	var problems []error
	for i, line := range strings.Split(strings.TrimSpace(manifest), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return fmt.Errorf("invalid APK manifest line %d", i+1)
		}
		name := filepath.Join(bundle, "apks", fields[1])
		data, err := os.ReadFile(name)
		if err == nil && fmt.Sprintf("%x", sha256.Sum256(data)) != fields[0] {
			err = errors.New("SHA-256 mismatch")
		}
		if err != nil {
			err = fmt.Errorf("APK %s (expected SHA-256 %s): %w", name, fields[0], err)
			if add != nil {
				return err
			}
			problems = append(problems, err)
		} else if add != nil {
			if err := add(i, fields[1], data); err != nil {
				return err
			}
		}
	}
	return errors.Join(problems...)
}
