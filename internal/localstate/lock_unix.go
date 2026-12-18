//go:build linux || darwin

package localstate

import (
	"errors"
	"os"
	"syscall"
)

func private(f *os.File, dir bool) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}

	return privateACL(f) && privateMode(info, uint32(os.Geteuid()), dir)
}

func privateMode(info os.FileInfo, uid uint32, dir bool) bool {
	st := info.Sys().(*syscall.Stat_t)
	if st.Uid != uid {
		return false
	}

	if dir {
		return info.IsDir() && info.Mode().Perm() == 0700
	}

	return info.Mode().IsRegular() && info.Mode().Perm() == 0600 && st.Nlink == 1
}

// Shared probes never contend with one another. Only a publisher takes
// an exclusive lock. Closing the descriptor releases either kind.
func tryLock(f *os.File, exclusive bool) (bool, error) {
	op := syscall.LOCK_SH
	if exclusive {
		op = syscall.LOCK_EX
	}

	err := syscall.Flock(int(f.Fd()), op|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}

	return err == nil, err
}

const safeOpen = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
