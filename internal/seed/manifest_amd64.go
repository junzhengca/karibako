//go:build amd64

package seed

import _ "embed"

//go:embed apks.sha256
var apkManifest string
