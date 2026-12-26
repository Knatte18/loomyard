// cpus_linux.go reads which of the machine's CPUs the farm server, and so its runs, may use.

package farmserve

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
)

// currentCPUs returns the CPUs the server's processes may use now, and the zero CPUs when they do not read.
func currentCPUs() farmwire.CPUs {
	cpus, err := readCPUs(peerengine.OnlineCPUsFile)
	if err != nil {
		netlog.Warn("farmserve: the CPUs of the farm did not read, so its runs name none", "err", err)
		return farmwire.CPUs{}
	}
	return cpus
}

// readCPUs returns the CPUs this process may use now, beside those the file at onlinePath lists as online.
func readCPUs(onlinePath string) (farmwire.CPUs, error) {
	// The runtime's own count stays as it was at the start, and a limit on the server's cgroup comes and goes.
	var allowed unix.CPUSet
	if err := unix.SchedGetaffinity(0, &allowed); err != nil {
		return farmwire.CPUs{}, fmt.Errorf("farmserve: read the CPUs this process may use: %w", err)
	}
	listed, err := os.ReadFile(onlinePath)
	if err != nil {
		return farmwire.CPUs{}, fmt.Errorf("farmserve: read the online CPUs: %w", err)
	}
	online, err := peerengine.ParseCPUs(strings.TrimSpace(string(listed)))
	if err != nil {
		return farmwire.CPUs{}, fmt.Errorf("farmserve: read %s: %w", onlinePath, err)
	}
	return farmwire.CPUs{Allowed: allowed.Count(), Online: len(online), InWSL: peerservice.InWSL()}, nil
}
