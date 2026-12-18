//go:build !cgo

package localstate

import "os"

func privateACL(*os.File) bool { return false }
