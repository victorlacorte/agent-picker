package main

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"
)

// unlockPTY makes the other end of a pseudo-terminal usable, and returns its path.
func unlockPTY(master *os.File) (string, error) {
	for _, request := range []uintptr{syscall.TIOCPTYGRANT, syscall.TIOCPTYUNLK} {
		if err := ioctl(master, request, nil); err != nil {
			return "", err
		}
	}
	var name [128]byte
	if err := ioctl(master, syscall.TIOCPTYGNAME, unsafe.Pointer(&name)); err != nil {
		return "", err
	}
	path, _, _ := bytes.Cut(name[:], []byte{0})
	return string(path), nil
}
