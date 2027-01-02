// renderededit.go declares what the engines share of the deny on an edit of a file heddle rendered:
// the verb their hooks run, the capability that verb needs, and the reason the agent is given.

package shuttleengine

import "path/filepath"

// RenderedEditHookVerb is the name of the hidden `lym shuttle` verb for a before-tool hook on a file edit.
// It prints the deny of a call that edits a file heddle rendered.
const RenderedEditHookVerb = "hook-rendered-edit"

// RenderedEditSteer is the reason an agent is given when its edit of a file heddle rendered is refused.
// It holds no quote or backslash, since it rides a JSON string.
const RenderedEditSteer = "lym heddle rendered a file this call edits, and its next render overwrites any edit of that file, so the call is refused. In a run, leave the file as it is: declare the change of a PATTERN entry in the decision record when your role writes that record, and otherwise ask your parent to record the change. Outside a run, change the entry with lym heddle set."

// EditedFilesReader is an optional capability of an engine:
// naming the files a call edits from its before-tool hook's input.
type EditedFilesReader interface {
	// EditedFiles returns the files the call in the hook input payload creates, changes, moves or deletes.
	// A call of a tool that edits no file gives none.
	EditedFiles(payload []byte) ([]string, error)
}

// FilesFrom returns files with each relative path joined to the directory cwd.
func FilesFrom(cwd string, files []string) []string {
	joined := make([]string, len(files))
	for i, file := range files {
		joined[i] = file
		if !filepath.IsAbs(file) {
			joined[i] = filepath.Join(cwd, file)
		}
	}
	return joined
}
