// farmwindow.go renders the shell script the farm window of a WSL farm machine runs.
// The script holds WSL up for as long as the window is open, and shows the farm's state in it.
// It also words the step a machine lacks before its farm can run.

package peerengine

import (
	"fmt"
	"strings"
)

// joinAsFarm is how the operator opts a machine in as a farm.
const joinAsFarm = "run `lym peer join --farm-for all` from a shell outside any lym session"

// MissingFarmStep returns the first step this machine lacks before its farm can run, with how to take it.
// It returns "" when no step is missing.
// farmUser says the machine has the farm user, and distro names its WSL distribution, empty outside WSL.
func MissingFarmStep(dirs Dirs, farmUser bool, distro string) (string, error) {
	record, err := ReadRecord(dirs)
	if err != nil {
		return "", err
	}
	if !record.Joined {
		return "This machine has not joined: " + joinAsFarm + ".", nil
	}
	if !record.Farms() {
		return "This machine joined with no farm role: " + joinAsFarm + ".", nil
	}
	if record.Mode == "" && farmUser {
		record.Mode = ModeFarmUser
	}
	lacking, err := LackingRootSteps(dirs, record, distro)
	if err != nil || len(lacking) == 0 {
		return "", err
	}
	step := lacking[0]
	return fmt.Sprintf("The %s is missing, since %s: %s", step.Name, step.Reason, step.Command), nil
}

// farmWindowScript is the shell script of the farm window.
// It shows the farm's state and never ends by itself, whatever becomes of the program that draws the state.
// Ctrl-C draws the window anew, and Ctrl-S does not stop its output.
// {opening} and {lym} stand for shell words to fill in.
const farmWindowScript = `# Farm window script written by ` + "`lym peer start`" + `; turning the farm on opens the window that runs it.
# This shell is what holds WSL up, so it never ends by itself.
trap : INT QUIT
# Ctrl-S would stop the window's output until Ctrl-Q.
stty -ixon 2>/dev/null
delay=5
while :; do
  printf '\033[H\033[2J%s\n' {opening}
  if {lym} ` + farmVerb + " " + FarmWatchMode + " " + FarmWindowFlag + `; then
    delay=5
    sleep 1
  else
    printf 'Trying again in %s seconds.\n' "$delay"
    sleep "$delay"
    delay=$((delay * 2))
    [ "$delay" -le 60 ] || delay=60
  fi
done
`

// renderFarmWindowScript returns the farm window's script, which draws the farm's state with the lym at the path lym.
func renderFarmWindowScript(lym string) string {
	return strings.NewReplacer(
		"{opening}", shellQuote("The farm's state is not shown yet. "+FarmWindowWarning), "{lym}", shellQuote(lym),
	).Replace(farmWindowScript)
}
