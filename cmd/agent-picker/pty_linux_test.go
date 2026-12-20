package main

import (
	"os"
	"strconv"
	"syscall"
	"unsafe"
)

// unlockPTY makes the other end of a pseudo-terminal usable, and returns its path.
func unlockPTY(master *os.File) (string, error) {
	var unlock, number int32
	if err := ioctl(master, syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)); err != nil {
		return "", err
	}
	if err := ioctl(master, syscall.TIOCGPTN, unsafe.Pointer(&number)); err != nil {
		return "", err
	}
	return "/dev/pts/" + strconv.Itoa(int(number)), nil
}
