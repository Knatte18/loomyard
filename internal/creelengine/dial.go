// dial.go connects to a hub's creel socket without following symbolic links.

package creelengine

import (
	"net"
	"path/filepath"
	"runtime"

	"github.com/Knatte18/loomyard/internal/beneath"
)

// DialSocket connects to the creel socket at path, which lies in a hub's socket directory under the creel root.
// On Linux it follows no symbolic link at the socket's directory or at the socket.
// On other systems it dials the path as it is.
func DialSocket(path string) (net.Conn, error) {
	if runtime.GOOS != "linux" {
		return net.Dial("unix", path)
	}
	hubDir := filepath.Dir(path)
	conn, err := beneath.Dial(filepath.Dir(hubDir), filepath.Join(filepath.Base(hubDir), filepath.Base(path)))
	if err != nil {
		return nil, err
	}
	return conn, nil
}
