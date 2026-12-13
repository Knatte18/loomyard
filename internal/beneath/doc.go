// Package beneath opens and dials paths under a root directory without following a symbolic link.
// It serves a caller that reaches a file or socket in a directory another process may write.
// A link planted at the path or above it reaches nothing.
// It works on Linux alone; elsewhere every call fails with errors.ErrUnsupported.
package beneath
