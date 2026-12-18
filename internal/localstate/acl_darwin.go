//go:build cgo

package localstate

/*
#include <errno.h>
#include <sys/acl.h>

// Extended ACLs can grant access independently of the mode bits.
static int no_acl(int fd) {
    acl_t acl = acl_get_fd_np(fd, ACL_TYPE_EXTENDED);
    if (!acl) return errno == ENOENT;

    acl_entry_t entry;
    int empty = acl_get_entry(acl, ACL_FIRST_ENTRY, &entry) == -1 && errno == EINVAL;
    acl_free(acl);
    return empty;
}
*/
import "C"

import "os"

func privateACL(f *os.File) bool { return C.no_acl(C.int(f.Fd())) != 0 }
