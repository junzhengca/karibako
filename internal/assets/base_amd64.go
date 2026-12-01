//go:build amd64

package assets

const (
	BaseFilename = "nocloud_alpine-3.23.4-x86_64-bios-tiny-r0.qcow2"
	BaseURL      = "https://dl-cdn.alpinelinux.org/alpine/v3.23/releases/cloud/" + BaseFilename
	BaseSHA512   = "d893833178d583b557a98d8097df235290172447f13a18b5060b67705bd77b2e23105c9689a505948589aea9f3a70cb18461b9df03a00103b91567a4ed869c28"
	baseLimit    = 128 << 20
)
