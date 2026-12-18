//go:build !linux && !darwin

package localstate

import "os"

const safeOpen = 0

func private(*os.File, bool) bool          { return false }
func tryLock(*os.File, bool) (bool, error) { return false, errUnsafe }
