package store

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// fPunchhole is fcntl's F_PUNCHHOLE, and punchhole what it takes.
const fPunchhole = 99

type punchhole struct {
	flags, reserved uint32
	offset, length  int64
}

// sparsen gives back the space of the zeros written out in a file. Unpacking a
// disk image writes them where its holes are close together. It is only a
// saving: what cannot be given back stays as it is.
func sparsen(path string) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return
	}
	defer f.Close()
	fd := int(f.Fd())
	// Holes are made of whole blocks of the disk's, which this is a multiple of.
	buf, zero := make([]byte, 64<<10), make([]byte, 64<<10)
	punch := func(from, to int64) {
		if to > from {
			hole := punchhole{offset: from, length: to - from}
			syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), fPunchhole, uintptr(unsafe.Pointer(&hole)))
		}
	}
	for at := int64(0); ; {
		start, err := unix.Seek(fd, at, unix.SEEK_DATA)
		if err != nil {
			return
		}
		end, err := unix.Seek(fd, start, unix.SEEK_HOLE)
		if err != nil || end <= start {
			return
		}
		// Zeros found so far, from run to where reading has got.
		p := start &^ int64(len(buf)-1)
		run := p
		for ; p+int64(len(buf)) <= end; p += int64(len(buf)) {
			if _, err := f.ReadAt(buf, p); err != nil {
				return
			}
			if !bytes.Equal(buf, zero) {
				punch(run, p)
				run = p + int64(len(buf))
			}
		}
		punch(run, p)
		at = end
	}
}
