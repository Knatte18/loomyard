// fileidentity_windows.go stands in for the read of a file's device and inode, which Windows does not give.

package tenting

// fileIdentity reports false: a Windows file has no device and inode to compare with the write probe's.
func fileIdentity(string) (string, bool) {
	return "", false
}
