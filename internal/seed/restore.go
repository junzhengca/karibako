package seed

import (
	"bytes"
	_ "embed"
	"os"
	"path/filepath"

	"github.com/kdomanski/iso9660"
)

//go:embed restore-linux.sh
var restoreLinuxScript []byte

// CreateLinuxRestore creates fresh SSH material and separate, private helper media.
func CreateLinuxRestore(instance, helper string) error {
	clientKey, clientPublic, err := keyPair()
	if err != nil {
		return err
	}
	hostKey, hostPublic, err := keyPair()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(instance, "identity"), clientKey, 0600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(instance, "known_hosts"), append([]byte("karibako "), hostPublic...), 0600); err != nil {
		return err
	}
	if err := writeRestoreISO(filepath.Join(instance, "seed.iso"), "KARIBAKO", map[string][]byte{
		"restored": []byte("restored sandbox\n"),
	}); err != nil {
		return err
	}
	return writeRestoreISO(filepath.Join(helper, "seed.iso"), "CIDATA", map[string][]byte{
		"meta-data": []byte("instance-id: karibako-restore-helper\nnetwork-interfaces: |\n  auto lo\n  iface lo inet loopback\n"),
		"user-data": restoreLinuxScript, "hostkey": hostKey, "authorized": clientPublic,
	})
}

func writeRestoreISO(path, label string, files map[string][]byte) (err error) {
	writer, err := iso9660.NewWriter()
	if err != nil {
		return err
	}
	defer writer.Cleanup()
	for name, data := range files {
		if err := writer.AddFile(bytes.NewReader(data), name); err != nil {
			return err
		}
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}()
	return writer.WriteTo(file, label)
}
