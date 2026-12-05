// hostexits.go serves the supervisor's host exits, the window, hibernate and deploy verbs, and holds their clients.
// No host exit takes a command line from the area.

package areaengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/state"
)

// The ways past a refused host exit.
const (
	windowWayForward = "way forward: run `lym reed window` on a worktree directly under the hub root"
	deployWayForward = "way forward: let the prime's Land row record the deploy of the commit it landed"
)

// Names of the deploy record and the lock beside it, inside the area state directory.
const (
	deployRecordName     = "deploy.json"
	deployRecordLockName = "deploy.json.lock"
)

// The lengths of a full commit id in hex: SHA-1 and SHA-256.
const (
	sha1CommitLength   = 40
	sha256CommitLength = 64
)

// DeployRecord is the area state directory's record of the hub's deploys.
// Only the supervisor's deploy verb and `lym area deploy` write it, and no process inside the area reads it.
type DeployRecord struct {
	// Pending is the landed commit that waits for the operator's deploy, empty when none waits.
	Pending string `json:"pending,omitempty"`
	// Deployed is the commit the operator last deployed, empty when none is recorded.
	Deployed string `json:"deployed,omitempty"`
}

// ReadDeployRecord reads the deploy record in the area state directory stateDir, empty when there is none.
func ReadDeployRecord(stateDir string) (DeployRecord, error) {
	record, _, err := state.ReadJSON[DeployRecord](deployRecordPath(stateDir), deployRecordLockPath(stateDir))
	if err != nil {
		return DeployRecord{}, fmt.Errorf("area: read the deploy record in %s: %w", stateDir, err)
	}
	return record, nil
}

// UpdateDeployRecord rewrites the deploy record in the area state directory stateDir with change applied to it.
// It holds the record's lock from the read to the write, so two writers never lose each other's change.
func UpdateDeployRecord(stateDir string, change func(record *DeployRecord)) error {
	err := state.UpdateJSON(deployRecordPath(stateDir), deployRecordLockPath(stateDir), func(record DeployRecord, _ bool) (DeployRecord, error) {
		change(&record)
		return record, nil
	})
	if err != nil {
		return fmt.Errorf("area: write the deploy record in %s: %w", stateDir, err)
	}
	return nil
}

// deployRecordPath answers the path of the deploy record in the area state directory stateDir.
func deployRecordPath(stateDir string) string {
	return filepath.Join(stateDir, deployRecordName)
}

// deployRecordLockPath answers the path of the deploy record's lock in the area state directory stateDir.
func deployRecordLockPath(stateDir string) string {
	return filepath.Join(stateDir, deployRecordLockName)
}

// IsCommitID reports whether text is a full commit id: 40 or 64 lowercase hex digits.
func IsCommitID(text string) bool {
	if len(text) != sha1CommitLength && len(text) != sha256CommitLength {
		return false
	}
	for _, r := range text {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// CheckWorktreeName refuses a name that is not one path element, and so names no direct child of the hub root.
func CheckWorktreeName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return fmt.Errorf("area: %q names no worktree directly under the hub root; %s", name, windowWayForward)
	}
	return nil
}

// WindowTitle answers the title of a window on the worktree named name.
// The title is name with every character dropped but ASCII letters and digits, dot, underscore and hyphen.
// No title so carries a character a terminal program or a shell reads as syntax.
func WindowTitle(name string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			return r
		default:
			return -1
		}
	}, name)
}

// window opens a terminal window attached to the worktree req names, and starts the window's placement child.
// The name must be one path element that opens as a directory under the hub root with no symbolic link followed.
// The title is built from the name alone.
// A refusal names the way forward.
func (s *supervisor) window(_ Peer, req Request) Answer {
	worktree, err := OpenWorktree(s.cfg.HubRoot, req.Worktree)
	if err != nil {
		return refusal(fmt.Sprintf("%v; %s", err, windowWayForward))
	}
	_ = worktree.Close()
	title := WindowTitle(req.Worktree)
	if title == "" {
		return refusal(fmt.Sprintf("area: the worktree name %q keeps no character a window title may carry; %s", req.Worktree, windowWayForward))
	}
	s.runOwnChild(func() { err = s.cfg.OpenWindow(req.Worktree, title) })
	if err != nil {
		return refusal(fmt.Sprintf("area: open a window on the worktree %s: %v; way forward: run `lym reed attach` there from a host shell", req.Worktree, err))
	}
	return Answer{OK: true}
}

// hibernate hibernates the machine, and does nothing else.
func (s *supervisor) hibernate(_ Peer, _ Request) Answer {
	var err error
	s.runOwnChild(func() { err = s.cfg.Hibernate() })
	if err != nil {
		return refusal(fmt.Sprintf("area: hibernate the machine: %v; way forward: hibernate it from a host shell", err))
	}
	return Answer{OK: true}
}

// recordDeploy records the commit req names as the pending deploy, which only the operator's `lym area deploy` runs.
// It refuses a request that names no full commit id.
func (s *supervisor) recordDeploy(_ Peer, req Request) Answer {
	if !IsCommitID(req.Commit) {
		return refusal(fmt.Sprintf("area: %q is no full commit id; %s", req.Commit, deployWayForward))
	}
	if err := UpdateDeployRecord(s.cfg.StateDir, func(record *DeployRecord) { record.Pending = req.Commit }); err != nil {
		return refusal(fmt.Sprintf("%v; %s", err, restartWayForward))
	}
	return Answer{OK: true}
}

// OpenWindowFromInside asks the supervisor of the area keyed hubKey to open a window on the worktree named name.
// It runs inside that area.
func OpenWindowFromInside(hubKey, name string) error {
	return askFromInside(hubKey, Request{Verb: VerbWindow, Worktree: name})
}

// HibernateFromInside asks the supervisor of the area keyed hubKey to hibernate the machine.
// It runs inside that area.
func HibernateFromInside(hubKey string) error {
	return askFromInside(hubKey, Request{Verb: VerbHibernate})
}

// RecordDeployFromInside asks the supervisor of the area keyed hubKey to record commit as the pending deploy.
// It runs inside that area.
func RecordDeployFromInside(hubKey, commit string) error {
	return askFromInside(hubKey, Request{Verb: VerbDeploy, Commit: commit})
}

// askFromInside sends req to the supervisor of the area keyed hubKey over a connection of its own.
// It fails on a refusal.
func askFromInside(hubKey string, req Request) error {
	userStateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return fmt.Errorf("area: the per-user lym state directory does not resolve: %w; way forward: set HOME to an absolute path", err)
	}
	client, err := DialInside(StateDir(userStateDir, hubKey))
	if err != nil {
		return err
	}
	defer client.Close()
	answer, err := client.Call(req)
	if err != nil {
		return err
	}
	if !answer.OK {
		return errors.New(answer.Refusal)
	}
	return nil
}
