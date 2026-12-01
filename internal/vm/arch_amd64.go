//go:build amd64

package vm

const (
	GuestArch        = "amd64"
	qemuSystemBinary = "qemu-system-x86_64"
	uefiCodeFilename = "edk2-x86_64-code.fd"
	uefiVarsFilename = "edk2-i386-vars.fd"
)
