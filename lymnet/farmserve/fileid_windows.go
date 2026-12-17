// fileid_windows.go names no file, since no farm server runs on Windows.

package farmserve

import "io/fs"

// fileID names a file; the zero fileID names none.
type fileID struct {
	device, inode uint64
}

// fileIDOf returns the zero id.
func fileIDOf(fs.FileInfo) fileID { return fileID{} }
