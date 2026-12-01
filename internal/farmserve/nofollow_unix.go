//go:build !windows

// nofollow_unix.go names the open flag that refuses a symlink.

package farmserve

import "syscall"

// openNoFollow makes an open fail on a path that is a symlink.
const openNoFollow = syscall.O_NOFOLLOW
