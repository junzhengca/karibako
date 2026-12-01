//go:build arm64

package vm

const (
	GuestArch        = "arm64"
	qemuSystemBinary = "qemu-system-aarch64"
	uefiCodeFilename = "edk2-aarch64-code.fd"
	uefiVarsFilename = "edk2-arm-vars.fd"
)
