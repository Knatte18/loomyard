// tidywaits.go chooses the waits between tasks the board-tidy agent judges and remembers those it judged.
// It also tells when places stand free with such a wait to judge.

package dobbyengine

import (
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// tidyWaitsInterval is the least time between two checks for free places with a wait to judge.
const tidyWaitsInterval = time.Minute

// tidyMemory is what the dobby keeps in memory only for the agents that tidy and describe.
type tidyMemory struct {
	// keptTidy and keptDescribe are the tidy and describer agents in flight the state record last showed.
	// A beam dobby whose worktree is gone stops them.
	keptTidy     *TidyState
	keptDescribe *DescribeState
	// tidyWaitsCheckedAt is when the dobby last looked for free places with a wait to judge.
	tidyWaitsCheckedAt time.Time
}

// TidyWaitState is what the dobby remembers of one wait a board-tidy agent was given.
type TidyWaitState struct {
	// Fingerprint is the wait's fingerprint when the agent was given it.
	Fingerprint string `json:"fingerprint"`
	// Judged reports that the agent wrote its report, so the wait is not listed again while the fingerprint stands.
	Judged bool `json:"judged,omitempty"`
}

// tidyWaitList is the waits for one board-tidy agent.
type tidyWaitList struct {
	// waits are those no agent has judged as they stand.
	waits []boardengine.CandidateWait
	// unseen reports whether one of waits was given to no agent as it stands.
	unseen bool
	// memory is what to remember once an agent is given waits; nil leaves the memory as it is.
	memory map[string]TidyWaitState
}

// listTidyWaits chooses from candidates the waits an agent is to judge, by what memory holds of those given before.
func listTidyWaits(candidates []boardengine.CandidateWait, memory map[string]TidyWaitState) tidyWaitList {
	list := tidyWaitList{memory: make(map[string]TidyWaitState, len(candidates))}
	for _, wait := range candidates {
		key := wait.Task + " on " + wait.Dependency
		given, found := memory[key]
		same := found && given.Fingerprint == wait.Fingerprint
		if same && given.Judged {
			list.memory[key] = given
			continue
		}
		list.memory[key] = TidyWaitState{Fingerprint: wait.Fingerprint}
		list.waits = append(list.waits, wait)
		list.unseen = list.unseen || !same
	}
	return list
}

// readTidyWaits reads the waits a board-tidy agent started now is to judge, none without a Deps.TidyWaits.
func (d *daemon) readTidyWaits(current State) (tidyWaitList, error) {
	if d.deps.TidyWaits == nil {
		return tidyWaitList{}, nil
	}
	candidates, err := d.deps.TidyWaits()
	if err != nil {
		return tidyWaitList{}, fmt.Errorf("read the waits between tasks: %w", err)
	}
	list := listTidyWaits(candidates, current.TidyWaits)
	tasks, err := d.deps.Tasks()
	if err != nil {
		return tidyWaitList{}, fmt.Errorf("read the board: %w", err)
	}
	carryJudgedWaits(list.memory, current.TidyWaits, tasks)
	return list, nil
}

// carryJudgedWaits adds to memory each judged wait of given that it lacks and whose two tasks are in tasks and not done.
func carryJudgedWaits(memory, given map[string]TidyWaitState, tasks []TaskView) {
	open := make(map[string]bool, len(tasks))
	for _, task := range tasks {
		open[task.Slug] = !boardengine.IsDoneStatus(task.Status)
	}
	for key, wait := range given {
		task, dependency, _ := strings.Cut(key, " on ")
		if _, listed := memory[key]; !listed && wait.Judged && open[task] && open[dependency] {
			memory[key] = wait
		}
	}
}

// freePlacesWait returns the waits to judge, and whether an agent is due for them before the landings are.
// It is due when places stand free, no released task is ready to start and one of the waits is new to every agent.
// It is never due within tidyWaitsInterval of the last check.
func (d *daemon) freePlacesWait(now time.Time, cfg Config, current State) (list tidyWaitList, due bool, err error) {
	if d.deps.TidyWaits == nil || d.passesHeld || current.ReadyHold != nil || now.Sub(d.tidyWaitsCheckedAt) < tidyWaitsInterval {
		return tidyWaitList{}, false, nil
	}
	running := d.runsInFlight(current)
	if running >= cfg.MaxRuns {
		return tidyWaitList{}, false, nil
	}
	d.tidyWaitsCheckedAt = now
	if ready, err := d.startsHeldOrReady(); err != nil || ready {
		return tidyWaitList{}, false, err
	}
	if d.deps.HubSlots != nil {
		hub, err := d.deps.HubSlots()
		if err != nil {
			return tidyWaitList{}, false, fmt.Errorf("read the runs in flight across the hub: %w", err)
		}
		if hub.OtherRuns+running >= hub.MaxRuns {
			return tidyWaitList{}, false, nil
		}
	}
	list, err = d.readTidyWaits(current)
	return list, err == nil && list.unseen, err
}

// startsHeldOrReady reports whether a pause covers the hub, or a released task of this dobby is ready to start.
func (d *daemon) startsHeldOrReady() (bool, error) {
	paused, err := d.deps.PauseCovers("")
	if err != nil {
		return false, fmt.Errorf("read the pause record: %w", err)
	}
	if paused {
		return true, nil
	}
	tasks, err := d.deps.Tasks()
	if err != nil {
		return false, fmt.Errorf("read the board: %w", err)
	}
	for _, task := range tasks {
		if !readyToStart(task, d.geom.WorktreeName, false) {
			continue
		}
		covered, err := d.deps.PauseCovers(task.Slug)
		if err != nil {
			return false, fmt.Errorf("read the pause record: %w", err)
		}
		if !covered {
			return true, nil
		}
	}
	return false, nil
}
