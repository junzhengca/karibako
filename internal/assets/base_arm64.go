//go:build arm64

package assets

const (
	BaseFilename = "nocloud_alpine-3.23.4-aarch64-uefi-tiny-r0.qcow2"
	BaseURL      = "https://dl-cdn.alpinelinux.org/alpine/v3.23/releases/cloud/" + BaseFilename
	BaseSHA512   = "2aec13bd7dd622053137ecd6f4ee7c0a8b7499763fb2ea60d42a510f6ddf510a64e8d63934d3939091b56bef522b344bb8eb1e331bc40097ff40bc4339ea662f"
	baseLimit    = 256 << 20
)
