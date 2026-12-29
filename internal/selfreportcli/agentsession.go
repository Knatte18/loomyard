// agentsession.go holds what an agent's session may do with a report under its hub's setting, and the refusals.

package selfreportcli

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/selfreportconfig"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// operatorFiles is the way forward that leaves the filing to the operator.
const operatorFiles = "give the report to the operator in your answer or final report, " +
	"who can file it with `" + selfreportconfig.CreateCommand + "` from a shell outside any lym session"

// agentSession is an agent's session and what its own hub lets it do with a report.
type agentSession struct {
	name    agentname.Name
	hubPath string
	mode    selfreportconfig.Mode
}

// readAgentSession returns the session of the agent called strandName.
// The hub is the one the agent's name carries, whatever directory the call runs in.
func readAgentSession(strandName string) (agentSession, error) {
	session, err := lookUpAgentSession(strandName)
	if err != nil {
		return agentSession{}, fmt.Errorf("selfreport: the setting %s of the hub of the agent session %s cannot be read, so nothing is filed; way forward for the agent: %s; cause, for the operator to settle: %w",
			selfreportconfig.KeyName(), strandName, operatorFiles, err)
	}
	return session, nil
}

// lookUpAgentSession finds the hub of the agent called strandName on this machine and reads its setting.
func lookUpAgentSession(strandName string) (agentSession, error) {
	name, hubPath, err := findAgentHub(strandName)
	if err != nil {
		return agentSession{}, err
	}
	cfg, err := selfreportconfig.LoadConfig(configengine.Dirs{Board: fabriclayout.BoltDir(hubPath)})
	if err != nil {
		return agentSession{}, err
	}
	return agentSession{name: name, hubPath: hubPath, mode: cfg.AgentIssues}, nil
}

// findAgentHub returns the parts of strandName and the path of its agent's hub on this machine.
func findAgentHub(strandName string) (name agentname.Name, hubPath string, err error) {
	name, err = agentname.Parse(strandName)
	if err != nil {
		return agentname.Name{}, "", err
	}
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return agentname.Name{}, "", err
	}
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		return agentname.Name{}, "", err
	}
	hubPath, err = records.Lookup(name.Shortname)
	if err != nil {
		return agentname.Name{}, "", err
	}
	return name, hubPath, nil
}

// primeOf returns the location of the prime worktree of the hub at hubPath, the one named after the hub.
func primeOf(hubPath string) (*lymcwd.Location, error) {
	return lymcwd.NamedWorktree(hubPath, strings.TrimSuffix(filepath.Base(hubPath), fabriclayout.HubSuffix))
}

// requireMode refuses the session a command that only want allows, naming what its hub's mode has it do instead.
func (s agentSession) requireMode(want selfreportconfig.Mode) error {
	if s.mode == want {
		return nil
	}
	wayForward := operatorFiles
	if command := s.mode.AgentCommand(); command != "" {
		wayForward = fmt.Sprintf("run `%s` with the same arguments", command)
	}
	return fmt.Errorf("selfreport: `%s` is refused from the agent session %s, since %s of its hub is %q; way forward: %s",
		want.AgentCommand(), s.name, selfreportconfig.KeyName(), s.mode, wayForward)
}
