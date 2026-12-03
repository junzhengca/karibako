package seed

import (
	"bytes"
	_ "embed"
	"os"
	"strings"

	"github.com/kdomanski/iso9660"
)

//go:embed prepare-systemd.sh
var prepareSystemdScript []byte

// CreateSystemdPreparation writes a seed for the disposable Alpine helper.
func CreateSystemdPreparation(path string) (err error) {
	writer, err := iso9660.NewWriter()
	if err != nil {
		return err
	}
	defer writer.Cleanup()
	if err := writer.AddFile(bytes.NewReader(prepareSystemdScript), "user-data"); err != nil {
		return err
	}
	metadata := "instance-id: karibako-prepare-local\nnetwork-interfaces: |\n  auto lo\n  iface lo inet loopback\n"
	if err := writer.AddFile(strings.NewReader(metadata), "meta-data"); err != nil {
		return err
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
	return writer.WriteTo(file, "CIDATA")
}
