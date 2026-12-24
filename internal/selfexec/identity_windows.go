//go:build windows

// identity_windows.go gives the Windows build no file identity and no exec,
// so a Watcher there never replaces the process.

package selfexec

// statIdentity returns no file identity on Windows.
func statIdentity(string) (identity, error) {
	return identity{}, errNoFileIdentity
}

// execSelf execs nothing on Windows.
func execSelf(string, []string, []string) error {
	return errNoFileIdentity
}
