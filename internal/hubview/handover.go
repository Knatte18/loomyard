// handover.go takes over the listening socket a replaced server left open for its new process.

package hubview

import (
	"fmt"
	"net"
	"os"
	"strconv"
)

// ListenerEnv is the environment variable that names the descriptor of a listening socket.
// A server leaves that socket open for the process it replaces itself with.
const ListenerEnv = "LYM_VIEW_LISTENER"

// InheritListener returns a listener on the listening TCP socket whose descriptor number is descriptor.
// It closes that descriptor, and no child process inherits the returned listener.
func InheritListener(descriptor string) (net.Listener, error) {
	number, err := strconv.ParseUint(descriptor, 10, 31)
	if err != nil {
		return nil, fmt.Errorf("read the inherited listener's descriptor: %w", err)
	}
	file := os.NewFile(uintptr(number), "hub view listener")
	defer file.Close()
	listener, err := net.FileListener(file)
	if err != nil {
		return nil, fmt.Errorf("listen on the inherited descriptor %d: %w", number, err)
	}
	if _, isTCP := listener.Addr().(*net.TCPAddr); !isTCP {
		_ = listener.Close()
		return nil, fmt.Errorf("the inherited descriptor %d listens on %s, which is no TCP address", number, listener.Addr())
	}
	return listener, nil
}
