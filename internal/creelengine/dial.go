// dial.go connects to a hub's creel socket, whose directory a hub in a closed area has agents write.

package creelengine

import (
	"fmt"
	"net"
	"path/filepath"
	"runtime"

	"github.com/Knatte18/loomyard/internal/areaengine"
)

// DialSocket connects to the creel socket at path, which lies in a hub's socket directory under the creel root.
// On Linux a process outside every area follows no symbolic link at the socket's directory or at the socket.
// A process inside an area dials the path as it is, since the area's grants decide what it connects to.
// So does every process on other systems.
func DialSocket(path string) (net.Conn, error) {
	if runtime.GOOS != "linux" {
		return net.Dial("unix", path)
	}
	_, inside, err := areaengine.HostProc().Self()
	if err != nil {
		return nil, fmt.Errorf("creel: tell whether this process runs inside an area: %w", err)
	}
	if inside {
		return net.Dial("unix", path)
	}
	hubDir := filepath.Dir(path)
	conn, err := areaengine.DialBeneath(filepath.Dir(hubDir), filepath.Join(filepath.Base(hubDir), filepath.Base(path)))
	if err != nil {
		return nil, err
	}
	return conn, nil
}
