//go:build 386 || amd64 || arm || arm64 || loong64 || riscv64 || s390x

package term

import "syscall"

// tcflsh is the TCFLSH request, which package syscall does not have. The
// number is not the same everywhere, so this file is built only where it
// is this one: the architectures whose ioctl numbers are the kernel's
// generic ones (include/uapi/asm-generic/ioctls.h, "#define TCFLSH
// 0x540B"). Those are x86 (386, amd64), arm64, riscv64 and loong64, which
// have no ioctls.h of their own, and arm and s390x, whose own only
// includes the generic one. The packages are built for amd64, 386, arm64,
// arm and riscv64 (.github/workflows/deb.yml).
//
// It is another number on mips (0x5407) and on powerpc (_IO('t', 31)),
// where 0x540B is some other request or none: see flush_other.go, which
// stops the build there.
const tcflsh = 0x540B

// tciflush is TCIFLUSH, the same everywhere but on some architectures Go
// does not build for: what was received and not read.
const tciflush = 0

// FlushInput discards what was typed on the terminal and not read yet
// (tcflush with TCIFLUSH). On anything that is not a terminal it is an
// error (ENOTTY).
func FlushInput(fd int) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), tcflsh, tciflush); errno != 0 {
		return errno
	}
	return nil
}
