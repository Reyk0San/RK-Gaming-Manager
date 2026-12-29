package backup

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func lockOperationFile(file *os.File) error {
	var offset windows.Overlapped
	err := windows.LockFileEx(windows.Handle(file.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, &offset)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return ErrOperationInProgress
	}
	if err != nil {
		return fmt.Errorf("lock backup directory: %w", err)
	}
	return nil
}
