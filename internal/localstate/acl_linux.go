package localstate

import "os"

// Linux POSIX ACL grants to named users are limited by the group mode mask.
func privateACL(*os.File) bool { return true }
