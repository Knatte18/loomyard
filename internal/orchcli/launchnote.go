// launchnote.go holds the note a launch of the orch joins to its prompt.
// The note also says whether a resume of the recorded session carries it.

package orchcli

// launchNote is a note a launch of the orch joins to its prompt.
// The zero launchNote joins nothing.
type launchNote struct {
	// text is the note; empty joins nothing.
	text string
	// onResume has a resume's restart prompt carry text too; otherwise only a fresh launch's prompt does.
	onResume bool
	// exitRelaunch has the launch record its session as an exit relaunch.
	// text is then the exit note, or empty when the note could not be made.
	exitRelaunch bool
}

// forResume returns the text a resume's restart prompt joins: text when onResume is set, else nothing.
func (n launchNote) forResume() string {
	if n.onResume {
		return n.text
	}
	return ""
}

// joinNote returns prompt with note joined after a blank line, or prompt alone when note is empty.
func joinNote(prompt, note string) string {
	if note == "" {
		return prompt
	}
	return prompt + "\n\n" + note
}
