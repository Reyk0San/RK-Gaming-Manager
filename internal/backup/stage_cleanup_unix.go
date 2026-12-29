//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package backup

import (
	"os"
	"syscall"
)

func archiveStageOwnedByProcess(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int64(stat.Uid) == int64(os.Geteuid())
}
