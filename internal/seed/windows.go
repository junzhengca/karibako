package seed

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/kdomanski/iso9660"
)

//go:embed user-data.ps1
var windowsUserData []byte

type windowsSeedMode int

const (
	windowsSeedNormal windowsSeedMode = iota
	windowsSeedCheck
	windowsSeedRestore
)

// CreateWindows writes a Windows guest VM's CIDATA ISO, SSH identity, and host key pin.
func CreateWindows(dir, guestBridgeExe string, services ...Services) error {
	return createWindows(dir, guestBridgeExe, windowsSeedNormal, services...)
}

// CreateWindowsCheck adds a flag to report diagnostic results on the serial console.
func CreateWindowsCheck(dir, guestBridgeExe string) error {
	return createWindows(dir, guestBridgeExe, windowsSeedCheck)
}

// CreateWindowsRestore renews access without interrupting the private provisioning transport.
func CreateWindowsRestore(dir string) error {
	return createWindows(dir, "", windowsSeedRestore)
}

func createWindows(dir, guestBridgeExe string, mode windowsSeedMode, services ...Services) (err error) {
	writer, err := iso9660.NewWriter()
	if err != nil {
		return err
	}
	defer writer.Cleanup()
	if mode == windowsSeedCheck {
		if err := writer.AddFile(bytes.NewReader(nil), "kb-check"); err != nil {
			return err
		}
	}

	var bindings Services
	if len(services) > 0 {
		bindings = services[0]
	}
	svcData, err := json.Marshal(bindings)
	if err != nil {
		return err
	}
	if err = writer.AddFile(bytes.NewReader(svcData), "services"); err != nil {
		return err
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
	script := bytes.ReplaceAll(bytes.ReplaceAll(windowsUserData, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
	for name, data := range map[string][]byte{
		"user-data":     script,
		"user-data.ps1": script,
		"meta-data":     []byte(metadata),
		"hostkey":       hostPriv,
		"authorized":    clientPub,
	} {
		if err = writer.AddFile(bytes.NewReader(data), name); err != nil {
			return err
		}
	}
	if mode == windowsSeedRestore {
		err = writer.AddFile(bytes.NewReader([]byte("rekey\n")), "restore")
	} else {
		err = writer.AddLocalFile(guestBridgeExe, "guestbridge.exe")
	}
	if err != nil {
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
		{"identity", clientPriv},
		{"known_hosts", append([]byte("karibako "), hostPub...)},
		{"seed.iso", nil},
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
