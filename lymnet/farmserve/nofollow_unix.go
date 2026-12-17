//go:build !windows

// nofollow_unix.go names the open flags that guard an open against what a run may put at its path.

package farmserve

import "syscall"

// openNoFollow makes an open fail on a path that is a symlink.
const openNoFollow = syscall.O_NOFOLLOW

// openNonBlock makes an open of a FIFO return without waiting for a writer.
const openNonBlock = syscall.O_NONBLOCK
