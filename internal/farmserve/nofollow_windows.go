// nofollow_windows.go stands in where an open has no flag that refuses a symlink or keeps a FIFO from blocking it.

package farmserve

// openNoFollow adds nothing: an exclusive create already fails on any existing path.
const openNoFollow = 0

// openNonBlock adds nothing, since no run puts a FIFO at a path there.
const openNonBlock = 0
