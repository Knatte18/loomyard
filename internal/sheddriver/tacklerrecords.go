// tacklerrecords.go declares what only a tackler's attempt holds:
// the role name, the verdict file and its words, the case brief and the envelope.
// It also declares the worktree snapshot.

package sheddriver

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/agentdirs"
)

// TacklerRole is the agent-name role of a tackler strand;
// a second tackler of a run takes the numbered form.
const TacklerRole = "tackler"

// The three verdict words a tackler writes.
const (
	TacklerVerdictResume   = ResumeVerdict
	TacklerVerdictHandBack = "hand-back"
	TacklerVerdictEscalate = "escalate"
)

// tacklerCaseBriefFileName is the case brief's file name in an attempt directory.
const tacklerCaseBriefFileName = "case-brief.md"

// WorktreeSnapshot is the state of a worktree a tackler must leave as it found it:
// the HEAD commit, the branch, and the content hash of every dirty path.
// Branch is empty when HEAD is detached.
type WorktreeSnapshot struct {
	Head   string            `json:"head"`
	Branch string            `json:"branch"`
	Dirty  map[string]string `json:"dirty"`
}

// Equal reports whether other records the same HEAD, branch, dirty-path set and dirty-path content hashes.
// A nil and an empty Dirty map are equal.
func (s WorktreeSnapshot) Equal(other WorktreeSnapshot) bool {
	return s.Head == other.Head && s.Branch == other.Branch && maps.Equal(s.Dirty, other.Dirty)
}

// TacklerCaseBriefPath names the case-brief.md of the attempt directory dir, in the folder the tackler writes in.
// Only an escalate writes it.
func TacklerCaseBriefPath(dir string) string {
	return filepath.Join(agentdirs.Verdict(dir), tacklerCaseBriefFileName)
}

// TacklerVerdict is verdict.yaml, the agent's own result.
// Verdict is TacklerVerdictResume, TacklerVerdictHandBack or TacklerVerdictEscalate.
// Goto names the row a resume moves the run back to, and is empty for a resume that continues where the run stands.
// Question is addressed to the run's parent and is set on a hand-back.
type TacklerVerdict struct {
	Verdict  string `yaml:"verdict"`
	Reason   string `yaml:"reason"`
	Goto     string `yaml:"goto"`
	Question string `yaml:"question"`
}

// ReadTacklerVerdict reads the verdict file at path;
// an absent file returns found false.
func ReadTacklerVerdict(path string) (TacklerVerdict, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return TacklerVerdict{}, false, nil
	}
	if err != nil {
		return TacklerVerdict{}, false, fmt.Errorf("sheddriver:read tackler verdict %q: %w", path, err)
	}
	var v TacklerVerdict
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&v); err != nil {
		return TacklerVerdict{}, false, fmt.Errorf("sheddriver:parse tackler verdict %q: %w", path, err)
	}
	switch v.Verdict {
	case TacklerVerdictResume, TacklerVerdictHandBack, TacklerVerdictEscalate:
	default:
		return TacklerVerdict{}, false, fmt.Errorf("sheddriver:tackler verdict %q: verdict %q is none of %q, %q or %q", path, v.Verdict, TacklerVerdictResume, TacklerVerdictHandBack, TacklerVerdictEscalate)
	}
	return v, true, nil
}

// TacklerEnvelope is envelope.json, the validated result for an attempt.
// Cause is empty for the agent's own verdict and names the failure that forced a hand-back otherwise.
type TacklerEnvelope struct {
	Verdict       string `json:"verdict"`
	Reason        string `json:"reason"`
	Question      string `json:"question"`
	Goto          string `json:"goto"`
	Cause         string `json:"cause"`
	Attempt       int    `json:"attempt"`
	AttemptDir    string `json:"attempt_dir"`
	VerdictPath   string `json:"verdict_path"`
	CaseBriefPath string `json:"case_brief_path"`
}
