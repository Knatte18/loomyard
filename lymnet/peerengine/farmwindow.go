// farmwindow.go renders the shell script the farm window of a WSL farm machine runs.
// The script holds WSL up for as long as the window is open, and shows the farm's state in it.

package peerengine

import "strings"

// farmWindowScript is the shell script of the farm window.
// It shows the farm's state and never ends by itself, whatever becomes of the program that draws the state.
// Ctrl-C draws the window anew.
// {opening} and {lym} stand for shell words the renderer fills in.
const farmWindowScript = `# Farm window script written by ` + "`lym peer start`" + `; the logon task opens the window that runs it.
# This shell is what holds WSL up, so it never ends by itself.
trap : INT QUIT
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
