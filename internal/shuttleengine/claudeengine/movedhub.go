// movedhub.go implements shuttleengine.HubMover for Claude.
// It renames the session folders of a moved hub in every known config directory.
// It names Claude Code's own settings files that hold the old place, and writes none of them.

package claudeengine

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/movedpath"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
)

var _ shuttleengine.HubMover = (*Claude)(nil)

// maxProjectDirName is the longest folder name Claude Code makes from a working directory alone.
// It cuts a longer one there and ends it with a hash.
const maxProjectDirName = 200

// claudeStateFileName is the file in which Claude Code keeps the folders it trusts and the settings of each.
const claudeStateFileName = ".claude.json"

// projectLocalSettingsFileName is the file of a project's settings that Claude Code keeps out of its repository.
const projectLocalSettingsFileName = "settings.local.json"

// MoveSessions implements shuttleengine.HubMover.
// A session folder is the hub's when a transcript in it names a working directory in the hub,
// and that directory gives the folder its name.
func (c *Claude) MoveSessions(move movedpath.Move, worktrees []string) (shuttleengine.MovedSessions, error) {
	// The known directories leave out accounts that cannot be read, whose sessions would then be lost unseen.
	if _, err := c.registeredAccounts(); err != nil {
		return shuttleengine.MovedSessions{}, err
	}
	configDirs := c.knownConfigDirs()
	expected := map[string]bool{}
	for _, worktree := range worktrees {
		for _, former := range move.Former(worktree) {
			expected[projectDirName(former)] = true
		}
	}
	var moved shuttleengine.MovedSessions
	var failures []error
	seen := map[string]bool{}
	for _, dir := range configDirs {
		projects := canonicalConfigDir(filepath.Join(dir, projectsDirName))
		if seen[projects] {
			continue
		}
		seen[projects] = true
		failures = append(failures, moveProjectDirs(projects, move, expected, &moved))
	}
	settings, err := c.settingsNaming(configDirs, worktrees, move)
	moved.Settings = settings
	return moved, errors.Join(append(failures, err)...)
}

// MendLaunchFiles implements shuttleengine.HubMover.
func (c *Claude) MendLaunchFiles(dir string, move movedpath.Move) (bool, error) {
	path := filepath.Join(dir, settingsFileName)
	return state.RewriteFile(path, lockPathOf(path), move.InJSON)
}

// moveProjectDirs renames the hub's session folders under projects and records in moved what it did.
// expected holds the former folder name of each worktree of the hub.
func moveProjectDirs(projects string, move movedpath.Move, expected map[string]bool, moved *shuttleengine.MovedSessions) error {
	entries, err := os.ReadDir(projects)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("claudeengine: list the session folders in %s: %w", projects, err)
	}
	var prefixes []string
	for _, former := range move.Former(move.Path()) {
		name := projectDirName(former)
		prefixes = append(prefixes, name[:min(len(name), maxProjectDirName)])
	}
	var failures []error
	for _, entry := range entries {
		beginsAlike := slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(entry.Name(), prefix) })
		if !entry.IsDir() || !beginsAlike {
			continue
		}
		folder := filepath.Join(projects, entry.Name())
		owners, err := readFolderOwners(folder, move)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if err := moveProjectDir(folder, owners, fitsFolder(entry.Name(), expected), moved); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// fitsFolder reports whether the session folder called name may be that of a folder in expected.
// The folder of an agent's own worktree below one of those fits too.
// expected holds folder names that are not cut short.
func fitsFolder(name string, expected map[string]bool) bool {
	nested := projectDirName("/" + claudeConfigDirName + "/worktrees/")
	for whole := range expected {
		if name == whole || strings.HasPrefix(name, whole+nested) {
			return true
		}
		if len(whole) > maxProjectDirName && len(name) > maxProjectDirName && strings.HasPrefix(name, whole[:maxProjectDirName]) {
			return true
		}
	}
	return false
}

// folderOwners is whose working directories gave a session folder its name, as its transcripts tell.
type folderOwners struct {
	// present is the present path of the hub's working directory; empty when no transcript names one.
	present string
	// outside is a working directory outside the hub; empty when no transcript names one.
	outside string
}

// moveProjectDir renames the session folder to the name its hub's working directory now gives it.
// A folder that must keep its name is added to what moved left.
// fitsHub reports whether the folder's name may be one that a folder of the hub gave.
func moveProjectDir(folder string, owners folderOwners, fitsHub bool, moved *shuttleengine.MovedSessions) error {
	leave := func(cause, wayForward string) {
		moved.Left = append(moved.Left, shuttleengine.LeftSessions{Folder: folder, Cause: cause, WayForward: wayForward})
	}
	if owners.present == "" {
		if fitsHub && owners.outside == "" {
			leave("its name fits a folder of the hub, but no transcript in it names a folder of the hub",
				"when its sessions are the hub's, rename the folder by hand to the name of the new path, with a dash for each character that is no letter or digit")
		}
		return nil
	}
	target := projectDirUnder(filepath.Dir(folder), owners.present)
	if target == folder {
		return nil
	}
	if owners.outside != "" {
		leave("it also holds sessions of "+owners.outside+", which is outside the hub",
			"move the transcripts of the hub's sessions to "+target+" by hand")
		return nil
	}
	if len(filepath.Base(target)) > maxProjectDirName || len(filepath.Base(folder)) > maxProjectDirName {
		leave(fmt.Sprintf("its name is over %d characters long, where Claude Code adds a hash of its own", maxProjectDirName),
			"start a session in "+owners.present+", move the transcripts into the folder that Claude Code makes for it, "+
				"then delete this folder when nothing else in it is needed")
		return nil
	}
	_, err := os.Lstat(target)
	switch {
	case err == nil:
		leave("a session folder "+target+" already exists", "move what you want to keep into that folder by hand, then delete this one")
		return nil
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("claudeengine: read the session folder %s: %w", target, err)
	}
	if err := os.Rename(folder, target); err != nil {
		return fmt.Errorf("claudeengine: rename a session folder: %w", err)
	}
	moved.Folders++
	return nil
}

// readFolderOwners reads whose working directories gave folder its name, from the transcripts in it.
func readFolderOwners(folder string, move movedpath.Move) (folderOwners, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return folderOwners{}, fmt.Errorf("claudeengine: read the session folder %s: %w", folder, err)
	}
	var owners folderOwners
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		workdir, err := namingWorkdir(filepath.Join(folder, entry.Name()), filepath.Base(folder))
		if err != nil {
			return folderOwners{}, err
		}
		if workdir == "" {
			continue
		}
		if present, inHub := move.Moved(workdir); inHub {
			owners.present = present
		} else {
			owners.outside = workdir
		}
	}
	return owners, nil
}

// namingWorkdir returns the first working directory in the transcript at path whose session folder is called name.
// It returns the empty string when the transcript holds none.
func namingWorkdir(path, name string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("claudeengine: read transcript %s: %w", path, err)
	}
	defer file.Close()
	reader := bufio.NewReader(file)
	for {
		line, err := reader.ReadBytes('\n')
		// A transcript that quotes such a record escapes its quotation marks.
		if bytes.Contains(line, []byte(`"cwd"`)) {
			var record struct {
				Workdir string `json:"cwd"`
			}
			if json.Unmarshal(line, &record) == nil && record.Workdir != "" && givesName(record.Workdir, name) {
				return record.Workdir, nil
			}
		}
		if errors.Is(err, io.EOF) {
			return "", nil
		}
		if err != nil {
			return "", fmt.Errorf("claudeengine: read transcript %s: %w", path, err)
		}
	}
}

// givesName reports whether Claude Code names the session folder of workdir name.
func givesName(workdir, name string) bool {
	whole := projectDirName(workdir)
	if len(whole) <= maxProjectDirName {
		return whole == name
	}
	return len(name) > maxProjectDirName && strings.HasPrefix(name, whole[:maxProjectDirName])
}

// settingsNaming returns Claude Code's own settings files that name the former place of move, each once.
// They are those in configDirs, the one beside the default config directory and the project settings in worktrees.
func (c *Claude) settingsNaming(configDirs, worktrees []string, move movedpath.Move) ([]string, error) {
	var candidates []string
	for _, dir := range configDirs {
		candidates = append(candidates, filepath.Join(dir, accountSettingsFileName), filepath.Join(dir, claudeStateFileName))
	}
	for _, worktree := range worktrees {
		project := filepath.Join(worktree, claudeConfigDirName)
		candidates = append(candidates, filepath.Join(project, accountSettingsFileName), filepath.Join(project, projectLocalSettingsFileName))
	}
	if home, err := c.homeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, claudeStateFileName))
	}
	var naming []string
	var failures []error
	seen := map[string]bool{}
	for _, candidate := range candidates {
		path := canonicalConfigDir(candidate)
		if seen[path] {
			continue
		}
		seen[path] = true
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("claudeengine: read Claude's settings file: %w", err))
			continue
		}
		if namesFormerPlace(data, move) {
			naming = append(naming, path)
		}
	}
	return naming, errors.Join(failures...)
}

// namesFormerPlace reports whether the settings in data hold a path into the former place of move.
// Data that is no valid JSON is read as plain text.
func namesFormerPlace(data []byte, move movedpath.Move) bool {
	rewritten, err := move.InJSON(data)
	if err != nil {
		return move.InText(string(data)) != string(data)
	}
	return !bytes.Equal(rewritten, data)
}
