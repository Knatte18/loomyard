// outside.go finds the processes of a hub that run outside its area's scopes, from facts the kernel reports.

package areacli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/proc"
)

// outsideProcesses are the processes of a hub found outside its area's scopes.
type outsideProcesses struct {
	// tmuxSocket is the socket a tmux server of the hub listens on outside the area.
	tmuxSocket string
	// tmuxServer is the pid of the server on tmuxSocket, or 0 when none answers.
	tmuxServer int
	// creelDaemon is the pid of the holder of the hub's creel daemon lock, or 0 when none holds it.
	creelDaemon int
	// lym are the pids of the lym processes working under the hub root.
	lym []int
}

// none reports whether no process was found.
func (o outsideProcesses) none() bool {
	return o.tmuxServer == 0 && o.creelDaemon == 0 && len(o.lym) == 0
}

// describe names each process found.
func (o outsideProcesses) describe() string {
	var found []string
	if o.tmuxServer != 0 {
		found = append(found, fmt.Sprintf("the tmux server %d on %s", o.tmuxServer, o.tmuxSocket))
	}
	if o.creelDaemon != 0 {
		found = append(found, fmt.Sprintf("the creel daemon %d", o.creelDaemon))
	}
	for _, pid := range o.lym {
		found = append(found, fmt.Sprintf("the lym process %d", pid))
	}
	return strings.Join(found, ", ")
}

// findOutside finds the processes of the hub at hubPath outside the area keyed hubKey.
// The process callerPID and its ancestors are left out.
// A link on the path of the creel daemon's lock fails it, naming the path.
func findOutside(hubPath, hubKey string, callerPID int) (outsideProcesses, error) {
	found := outsideProcesses{tmuxSocket: filepath.Join(hostTmuxDir(), hubKey)}
	server, answers, err := areaengine.HostTmuxServer(found.tmuxSocket)
	if err != nil {
		return found, err
	}
	if answers {
		found.tmuxServer = server
	}
	if found.creelDaemon, err = creelDaemonPID(hubPath, callerPID); err != nil {
		return found, err
	}
	found.lym, err = outsideLymProcesses(hubPath, hubKey, callerPID)
	return found, err
}

// creelDaemonPID answers the pid of the holder of the creel daemon lock of the hub at hubPath, or 0 when none holds it.
// The process callerPID and its ancestors count as none.
func creelDaemonPID(hubPath string, callerPID int) (int, error) {
	lockPath := hubgeom.CreelGeometryAt(hubPath, "", "").LockPath
	relative, err := filepath.Rel(hubPath, lockPath)
	if err != nil {
		return 0, fmt.Errorf("area: name the creel daemon's lock under the hub: %w", err)
	}
	pid, held, err := lockHolderBeneath(hubPath, relative)
	if err != nil {
		return 0, fmt.Errorf("area: find the holder of the creel daemon's lock %s: %w; way forward: remove a link on that path, then run the verb again", lockPath, err)
	}
	if !held || pid == callerPID || proc.IsAncestor(pid) {
		return 0, nil
	}
	return pid, nil
}

// outsideLymProcesses answers the pids of the lym processes working in the hub at hubPath outside the area keyed hubKey,
// but this process, callerPID and their ancestors.
func outsideLymProcesses(hubPath, hubKey string, callerPID int) ([]int, error) {
	pids, err := areaengine.HostProc().HostProcesses(hubPath, hubKey, []int{os.Getpid(), callerPID}, areaengine.IsLymBinary)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(pids, proc.IsAncestor), nil
}
