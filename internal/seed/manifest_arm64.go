//go:build arm64

package seed

import _ "embed"

//go:embed apks_arm64.sha256
var apkManifest string
