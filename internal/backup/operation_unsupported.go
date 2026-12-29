//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly && !windows

package backup

import (
	"fmt"
	"os"
)

func lockOperationFile(_ *os.File) error {
	return fmt.Errorf("backup directory locking is unsupported on this platform")
}
