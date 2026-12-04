// capper.go caps memory for a process inside an area by asking the area's supervisor.

package areaengine

import (
	"errors"
	"fmt"
)

// InsideCapper caps memory for a process inside an area, one supervisor request per call.
type InsideCapper struct {
	// StateDir is the area state directory, which holds the supervisor's socket.
	StateDir string
}

// CapMemory asks the supervisor to move process pid into a new scope of kind, `pane` or `run`, capped at limit bytes.
// It answers the scope's cgroup path.
func (c InsideCapper) CapMemory(pid int, limit int64, kind string) (string, error) {
	answer, err := c.ask(Request{Verb: VerbCapMemory, PID: pid, Limit: limit, Kind: ScopeKind(kind)})
	if err != nil {
		return "", fmt.Errorf("area: cap the memory of process %d: %w", pid, err)
	}
	return answer.Cgroup, nil
}

// KillScope asks the supervisor to kill every process of the scope whose cgroup is cgroup.
func (c InsideCapper) KillScope(cgroup string) error {
	if _, err := c.ask(Request{Verb: VerbKillScope, Cgroup: cgroup}); err != nil {
		return fmt.Errorf("area: kill the scope %s: %w", cgroup, err)
	}
	return nil
}

// ask sends req to the supervisor over a connection of its own and fails on a refusal.
func (c InsideCapper) ask(req Request) (Answer, error) {
	client, err := DialInside(c.StateDir)
	if err != nil {
		return Answer{}, err
	}
	defer client.Close()
	answer, err := client.Call(req)
	if err != nil {
		return Answer{}, err
	}
	if !answer.OK {
		return Answer{}, errors.New(answer.Refusal)
	}
	return answer, nil
}
