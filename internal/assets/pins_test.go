package assets

import (
	"path"
	"strings"
	"testing"
)

// Overlays record their backing image by cached filename, so a refreshed pin must use a new filename.
func TestPresetFilenamesNameTheirRelease(t *testing.T) {
	for _, distro := range []string{"alpine", "ubuntu", "debian"} {
		image, err := LinuxPreset(distro)
		if err != nil {
			t.Fatal(err)
		}
		release := path.Base(image.URL)
		if distro == "ubuntu" {
			release = strings.TrimPrefix(path.Base(path.Dir(image.URL)), "release-")
		}
		if !strings.Contains(image.Filename, release) {
			t.Errorf("%s cache filename %q does not name its release %q", distro, image.Filename, release)
		}
	}
}
