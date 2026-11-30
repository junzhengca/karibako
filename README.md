# Karibako

Karibako is a local CLI for running a coding task in its own Linux virtual machine. The implementation targets Windows 11 Home x64 with QEMU/WHPX and an x86-64 Alpine Linux guest. Host support is based on a real VM boot, command execution, workspace recovery, and teardown on the target. Development is in progress.

The sandbox uses its own disk and kernel. The planned default gives it a copy of the requested checkout and a private virtio-serial control connection. Commits and artifacts return to local staging on request.
