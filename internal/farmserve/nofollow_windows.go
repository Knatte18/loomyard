// nofollow_windows.go stands in where an open has no flag that refuses a symlink.

package farmserve

// openNoFollow adds nothing: an exclusive create already fails on any existing path.
const openNoFollow = 0
