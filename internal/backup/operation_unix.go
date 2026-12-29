//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package backup

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func lockOperationFile(file *os.File) error {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
		return ErrOperationInProgress
	}
	if err != nil {
		return fmt.Errorf("lock backup directory: %w", err)
	}
	return nil
}
