// record.go declares the owner record: the Record type and its constructors.
// Register and RegisterOrch write the record files; IsRegistered, List and Owners read them.

package runproc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/state"
)

// HubOwner is the owner of the processes that belong to the hub rather than to one run.
// It is the Bolt checkout's directory name, which the fabric slug check refuses as reserved hub geometry,
// so no slug can take it.
const HubOwner = lymcwd.BoltDirName

// The roles a registered process plays for its owner.
const (
	// RoleDriver is the Go driver of a shed run.
	RoleDriver = "driver"
	// RoleLoop is a step loop of a run.
	RoleLoop = "loop"
	// RoleBatten is the batten process that holds a run.
	RoleBatten = "batten"
	// RoleBootstrap is the child of a batten pass that bootstraps the run of a task worktree.
	RoleBootstrap = "bootstrap"
	// RolePush is a detached push.
	RolePush = "push"
	// RoleSync is a detached board sync.
	RoleSync = "sync"
	// RoleDobby is a beam's dobby daemon.
	RoleDobby = "dobby"
	// RoleCapture is the detached child that runs a task's regression capture.
	RoleCapture = "capture"
	// RoleSession is the pane process of an interactive agent session.
	RoleSession = "session"
	// RoleGate is a detached `lym gate` runner of a capped gate call.
	RoleGate = "gate"
	// RoleTeardown is the detached child that holds a pair's teardown lock to run the remote steps of its teardown.
	RoleTeardown = "teardown"
	// RoleSlackRelay is the hub's Slack relay, registered under HubOwner.
	RoleSlackRelay = "slack-relay"
	// RoleAdopt is the role the detached adopt worker of an older lym registered under HubOwner.
	// A record of one is still spared at a subject's process end.
	RoleAdopt = "adopt"
	// RoleOrch is the provider process of a worktree's orch session.
	// The orch's start registers it under the beam's slug, or HubOwner for the prime.
	RoleOrch = "orch"
	// RoleBoardServer is the role the board server of an older lym registered under HubOwner.
	// A record of one is still ended and pruned with the hub's other processes at a subject's process end.
	RoleBoardServer = "board-server"
	// RolePlacement is the detached child that places a terminal window opened from inside a task's run.
	RolePlacement = "placement"
	// RoleFarmListener is the hub's gate farm listener, registered under HubOwner.
	// It serves the whole hub, so a subject's process end leaves it alone.
	RoleFarmListener = "farm-listener"
	// RoleFarmStarter is a start of the hub's gate farm server over SSH, registered under HubOwner.
	// It serves the whole hub, so a subject's process end leaves it alone.
	RoleFarmStarter = "farm-starter"
	// RoleViewAction is a `lym` verb the hub view runs as the operator's child.
	// It is registered under the owner of the run it acts on, or HubOwner for a verb in the prime.
	RoleViewAction = "view-action"
	// RoleActionRunner is the detached runner of an action's script, registered under HubOwner.
	// Its script changes things outside the hub, so a subject's process end leaves it alone.
	RoleActionRunner = "action-runner"
)

// Record is one registered process of a run.
type Record struct {
	// PID is the process id.
	PID int `json:"pid"`
	// PGID is the pid when the process leads its own group, and zero when it does not or the platform cannot signal groups.
	PGID int `json:"pgid"`
	// StartTime is the process's start time in the form proc.StartTime returns, empty where none can be read.
	StartTime string `json:"start_time"`
	// Role is what the process does for its owner.
	Role string `json:"role"`
	// Argv is the process's command line.
	Argv []string `json:"argv"`
	// RegisteredAt is when the record was built.
	RegisteredAt time.Time `json:"registered_at"`
	// InProcess marks work the process runs for the owner inside itself, so no end signals the process for this record.
	InProcess bool `json:"in_process,omitempty"`
}

// ChildRecord builds the record of a child a spawner has just started as a detached process.
// The child leads its own group on every platform but Windows, where a child's group cannot be signalled.
func ChildRecord(pid int, role string, argv []string) Record {
	startTime, _ := proc.StartTime(pid)
	record := Record{PID: pid, StartTime: startTime, Role: role, Argv: argv, RegisteredAt: time.Now().UTC()}
	if runtime.GOOS != "windows" {
		record.PGID = pid
	}
	return record
}

// SelfRecord builds the record of the calling process.
// Its group is recorded only when the process leads it,
// so a role started inside a shell's group is never group-signalled.
func SelfRecord(role string) Record {
	record := processRecord(os.Getpid(), role)
	record.Argv = os.Args
	return record
}

// InProcessRecord builds the record of work the calling process runs for an owner inside itself, under role.
// It names the calling process and its command line, with no group, and carries InProcess,
// so no end signals the process for it.
// The caller removes it through Remove once the work ends.
func InProcessRecord(role string) Record {
	record := SelfRecord(role)
	record.PGID, record.InProcess = 0, true
	return record
}

// processRecord builds the record of the running process pid under role, with no command line.
// Its group is recorded only when the process leads it.
func processRecord(pid int, role string) Record {
	startTime, _ := proc.StartTime(pid)
	record := Record{PID: pid, StartTime: startTime, Role: role, RegisteredAt: time.Now().UTC()}
	stats, err := proc.ListStats()
	if err != nil {
		return record
	}
	for _, entry := range stats {
		if entry.PID == pid && entry.PGID == pid {
			record.PGID = pid
		}
	}
	return record
}

// RegisterOrch registers pid, the provider process of a worktree's orch session, under owner in dir as RoleOrch.
// The process runs in its pane rather than as the caller's child, so its group is read from the process table.
// The record outlives the orch's strand and is pruned once the process is gone.
func RegisterOrch(dir, owner string, pid int) error {
	return Register(dir, owner, processRecord(pid, RoleOrch))
}

// IsRegistered reports whether a live record of owner in dir names pid under role.
func IsRegistered(dir, owner, role string, pid int) (bool, error) {
	records, err := List(dir, owner)
	if err != nil {
		return false, err
	}
	for _, record := range records {
		if record.PID == pid && record.Role == role {
			return true, nil
		}
	}
	return false, nil
}

// Register writes the record of one process of owner under dir, replacing the file of the same pid and start time.
// dir is supplied by the caller; the record lands at <dir>/<owner>/<pid>-<start time>.json.
func Register(dir, owner string, rec Record) error {
	path := recordPath(dir, owner, rec)
	if err := state.WriteJSON(path, path+".lock", rec); err != nil {
		return fmt.Errorf("runproc: register %s of %s: %w", rec.Role, owner, err)
	}
	logger.Info("runproc: registered a process", "owner", owner, "role", rec.Role, "pid", rec.PID, "pgid", rec.PGID)
	return nil
}

// Remove deletes the record of one process of owner under dir, with its lock file and its end notice.
// It is for the process that waited on a registered child and saw it end; it signals nothing.
// A file already gone is no error, since a listing may have pruned it first.
func Remove(dir, owner string, rec Record) error {
	path := recordPath(dir, owner, rec)
	for _, name := range []string{path, path + ".lock"} {
		if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("runproc: remove the %s record of %s: %w", rec.Role, owner, err)
		}
	}
	return removeEndNotice(dir, owner, rec)
}

// recordPath returns the file holding rec under owner's directory in dir.
func recordPath(dir, owner string, rec Record) string {
	return filepath.Join(dir, owner, fmt.Sprintf("%d-%s.json", rec.PID, rec.StartTime))
}

// lister reads the records of an owner against the liveness seams,
// so a test reaches the Windows branch and a zombie on any platform.
type lister struct {
	startTime func(pid int) (string, bool)
	// isAlive reports whether the pid answers, a zombie included.
	isAlive func(pid int) bool
	// isRunning reports whether the pid answers and is not a zombie.
	isRunning func(pid int) bool
}

// productionLister is the lister over the real process table.
func productionLister() lister {
	return lister{startTime: proc.StartTime, isAlive: proc.IsAlive, isRunning: proc.IsRunning}
}

// List returns the live records of one owner, ordered by pid.
// It removes every record whose process is gone or whose pid now carries another start time.
// It removes the record's lock file and end notice with it, and skips a record file that does not decode.
// A record whose process is a zombie is left out of the result but kept on disk.
// Members of its group may still run and an end must still reach them,
// so the record is removed once the zombie is reaped.
// A missing owner directory lists nothing.
func List(dir, owner string) ([]Record, error) {
	return productionLister().list(dir, owner)
}

// Owners returns List for every owner directory under dir, leaving out an owner with no live record.
func Owners(dir string) (map[string][]Record, error) {
	return productionLister().owners(dir)
}

func (l lister) owners(dir string) (map[string][]Record, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string][]Record{}, nil
		}
		return nil, fmt.Errorf("runproc: list owners: %w", err)
	}
	owners := map[string][]Record{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		records, err := l.list(dir, entry.Name())
		if err != nil {
			return nil, err
		}
		if len(records) > 0 {
			owners[entry.Name()] = records
		}
	}
	return owners, nil
}

func (l lister) list(dir, owner string) ([]Record, error) {
	ownerDir := filepath.Join(dir, owner)
	entries, err := os.ReadDir(ownerDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("runproc: list %s: %w", owner, err)
	}
	var records []Record
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(ownerDir, entry.Name())
		record, found, err := state.ReadJSON[Record](path, path+".lock")
		if err != nil || !found {
			continue
		}
		present, running := l.liveness(record)
		if !present {
			_ = os.Remove(path)
			_ = os.Remove(path + ".lock")
			_ = removeEndNotice(dir, owner, record)
			continue
		}
		if running {
			records = append(records, record)
		}
	}
	slices.SortFunc(records, func(a, b Record) int { return a.PID - b.PID })
	return records, nil
}

// liveness reports whether the record's process is still the one that was registered, and whether it runs.
// present is false when the pid is gone or carries another start time;
// running is false for a zombie, which has ended though its parent has not reaped it.
// Where no start time can be read, as on Windows, a record with an empty start time is present while its pid answers.
func (l lister) liveness(record Record) (present, running bool) {
	if !l.isAlive(record.PID) {
		return false, false
	}
	if startTime, ok := l.startTime(record.PID); ok {
		if startTime != record.StartTime {
			return false, false
		}
	} else if record.StartTime != "" {
		return false, false
	}
	return true, l.isRunning(record.PID)
}
