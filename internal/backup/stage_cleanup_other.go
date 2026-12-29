//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly

package backup

import "os"

// No portable owner check for this platform; preserve rather than guess.
func archiveStageOwnedByProcess(_ os.FileInfo) bool {
	return false
}
