// uvcommand.go finds the uv command of a run that installs packages from the addresses a uv.lock names.

package farmcaller

import (
	"path"
	"slices"
	"strings"
)

// uvProgram is the name of uv's program in a command.
const uvProgram = "uv"

// uvValueOptions are uv's global options whose value is the next word.
var uvValueOptions = []string{"--directory", "--project", "--config-file", "--cache-dir", "--color", "--allow-insecure-host"}

// uvRunValueOptions are the options of `uv run`, beside uvValueOptions, whose value is the next word.
// An option missing from the list makes its value read as the started program,
// so a later option that stops the sync goes unseen and the run stays local, which is the safe direction.
var uvRunValueOptions = []string{
	"--extra", "--no-extra", "--group", "--no-group", "--only-group", "--no-editable-package", "--env-file",
	"--with", "-w", "--with-editable", "--with-requirements", "--package", "--python-platform", "--python", "-p",
	"--index", "--default-index", "--find-links", "-f", "--index-url", "-i", "--extra-index-url", "--index-strategy",
	"--keyring-provider", "--upgrade-package", "-P", "--upgrade-group", "--resolution", "--prerelease",
	"--prerelease-package", "--fork-strategy", "--exclude-newer", "--exclude-newer-package", "--no-sources-package",
	"--reinstall-package", "--link-mode", "--config-setting", "-C", "--config-settings-package",
	"--no-build-isolation-package", "--no-build-package", "--no-binary-package", "--refresh-package",
}

// uvNoSyncOptions are the options with which `uv run` leaves the environment as it is.
var uvNoSyncOptions = []string{"--no-sync", "--no-project"}

// shellSeparators replaces what stands between two shell commands with a line feed.
// It replaces a quotation mark and a backslash with a space,
// so a command quoted for another shell reads as one of the line's own, and a continued line reads as one.
var shellSeparators = strings.NewReplacer(
	"&", "\n", "|", "\n", ";", "\n", "(", "\n", ")", "\n", "`", "\n",
	`"`, " ", "'", " ", `\`, " ",
)

// lockSyncCommand returns the first uv command of commands that installs packages from the addresses a uv.lock names.
// It is uv's name and its verb, such as `uv run`, and "" when there is none.
// A command that a script or a variable holds is not seen.
func lockSyncCommand(commands []RunCommand) string {
	for _, command := range commands {
		for line := range strings.Lines(shellSeparators.Replace(strings.Join(command.Words, " "))) {
			words := strings.Fields(line)
			for i, word := range words {
				if path.Base(word) != uvProgram {
					continue
				}
				verb, rest := uvVerb(words[i+1:])
				if verb == "sync" || verb == "run" && uvRunSyncs(rest) {
					return uvProgram + " " + verb
				}
			}
		}
	}
	return ""
}

// uvRunSyncs reports whether `uv run` with words, those after the verb, syncs the environment.
// Only uv's own options count, which end at `--` or at the program it starts.
func uvRunSyncs(words []string) bool {
	for i := 0; i < len(words); i++ {
		word := words[i]
		if word == "--" || !strings.HasPrefix(word, "-") {
			break
		}
		if slices.Contains(uvNoSyncOptions, word) {
			return false
		}
		if slices.Contains(uvValueOptions, word) || slices.Contains(uvRunValueOptions, word) {
			i++
		}
	}
	return true
}

// uvVerb returns the verb among words, those after uv's program name, and the words after the verb.
// It returns "" for words that hold no verb.
func uvVerb(words []string) (verb string, rest []string) {
	for i := 0; i < len(words); i++ {
		if slices.Contains(uvValueOptions, words[i]) {
			i++
			continue
		}
		if !strings.HasPrefix(words[i], "-") {
			return words[i], words[i+1:]
		}
	}
	return "", nil
}
