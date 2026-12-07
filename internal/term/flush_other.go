//go:build !(386 || amd64 || arm || arm64 || loong64 || riscv64 || s390x)

package term

// The build stops here on an architecture flush.go does not name, with
// the constant below as its message. FlushInput needs the number of the
// TCFLSH ioctl, which differs between architectures and is not in package
// syscall; a wrong one would discard nothing, or do something else to the
// terminal, and migrate's picker would then take keys typed ahead for
// answers. To build for this architecture, look its TCFLSH up in the
// kernel's arch/<arch>/include/uapi/asm/ioctls.h and give it a file like
// flush.go.
const _ = term_FlushInput_has_no_TCFLSH_number_for_this_architecture_see_internal_term_flush_go
