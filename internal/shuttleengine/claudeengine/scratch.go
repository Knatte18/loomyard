// scratch.go implements shuttleengine.ScratchLocator for Claude.
// It finds the directories for temporary files that a worktree's ended sessions recorded in their transcripts.

package claudeengine

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/lazyregexp"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var _ shuttleengine.ScratchLocator = (*Claude)(nil)

const (
	// scratchpadDirName is the name of a session's scratchpad directory.
	scratchpadDirName = "scratchpad"
	// numberedScratchDirName holds one directory per session number under Claude's directory for temporary files.
	numberedScratchDirName = "s"
)

// sessionNumberPattern matches the name of a session's directory under numberedScratchDirName.
var sessionNumberPattern = lazyregexp.New(`^[0-9]+$`)

// scratchRecord is what a transcript records of the environment its session, or a subagent of it, started in.
type scratchRecord struct {
	WorkingDirectory    string `json:"workingDirectory"`
	ScratchpadDirectory string `json:"scratchpadDirectory"`
}

// EndedScratchDirs returns the directories for temporary files of the ended sessions recorded under worktree.
// The scratchpad and the task outputs of a session and its subagents lie in them.
// Only a record that names worktree, or a directory below it, as the working directory counts.
// A forked session's transcript also holds the records of the session it came from.
// A directory that a live session records too is left out.
// The directories exist, and are sorted.
func (c *Claude) EndedScratchDirs(worktree string) ([]string, error) {
	sessions, err := c.LocateSessions(worktree)
	if err != nil {
		return nil, err
	}
	registries := c.registryDirs()
	tents, tentErr := c.liveTents()
	ended, live := map[string]bool{}, map[string]bool{}
	for _, session := range sessions {
		id := strings.TrimSuffix(session.ID, ".jsonl")
		found := ended
		_, held, err := sessionHolder(id, registries, proc.IsAlive, proc.StartTime)
		_, inTent := tents[id]
		// A session that ends during the read removes its registry entry.
		if held || inTent || tentErr != nil || (err != nil && !errors.Is(err, fs.ErrNotExist)) {
			found = live
		}
		for _, transcript := range append([]shuttleengine.TranscriptRef{session.TranscriptRef}, session.Forks...) {
			records, err := scratchRecordsIn(transcript.Ref)
			if err != nil {
				return nil, err
			}
			for _, record := range records {
				if record.WorkingDirectory != worktree && !strings.HasPrefix(record.WorkingDirectory, worktree+string(filepath.Separator)) {
					continue
				}
				for _, dir := range sessionScratchDirs(record, id) {
					found[dir] = true
				}
			}
		}
	}
	maps.DeleteFunc(ended, func(dir string, _ bool) bool { return live[dir] })
	return slices.Sorted(maps.Keys(ended)), nil
}

// scratchRecordsIn returns the environment records of the transcript at path that name a scratchpad.
func scratchRecordsIn(path string) ([]scratchRecord, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("claudeengine: read transcript %s: %w", path, err)
	}
	defer file.Close()
	var records []scratchRecord
	reader := bufio.NewReader(file)
	for {
		line, err := reader.ReadBytes('\n')
		// A transcript that quotes such a record escapes its quotation marks.
		if bytes.Contains(line, []byte(`"scratchpadDirectory"`)) {
			var entry struct {
				Attachment struct {
					Type     string        `json:"type"`
					Snapshot scratchRecord `json:"snapshot"`
				} `json:"attachment"`
			}
			if json.Unmarshal(line, &entry) == nil && entry.Attachment.Type == "environment" {
				records = append(records, entry.Attachment.Snapshot)
			}
		}
		if errors.Is(err, io.EOF) {
			return records, nil
		}
		if err != nil {
			return nil, fmt.Errorf("claudeengine: read transcript %s: %w", path, err)
		}
	}
}

// sessionScratchDirs returns the existing directories that Claude keeps for the session sessionID alone, as record tells.
// They are the one that holds the scratchpad and the one named after the session.
// A scratchpad at a path of any other form than Claude's own gives none.
func sessionScratchDirs(record scratchRecord, sessionID string) []string {
	scratchpad := record.ScratchpadDirectory
	if !filepath.IsAbs(scratchpad) || filepath.Clean(scratchpad) != scratchpad || filepath.Base(scratchpad) != scratchpadDirName {
		return nil
	}
	holder := filepath.Dir(scratchpad)
	root := filepath.Dir(filepath.Dir(holder))
	if filepath.Base(root) != "claude-"+strconv.Itoa(os.Getuid()) {
		return nil
	}
	named := filepath.Join(projectDirUnder(root, record.WorkingDirectory), sessionID)
	numbered := filepath.Base(filepath.Dir(holder)) == numberedScratchDirName && sessionNumberPattern().MatchString(filepath.Base(holder))
	if holder != named && !numbered {
		return nil
	}
	dirs := []string{named}
	if numbered {
		dirs = append(dirs, holder)
	}
	return slices.DeleteFunc(dirs, func(dir string) bool {
		return !isRealDir(root) || !isRealDir(filepath.Dir(dir)) || !isRealDir(dir)
	})
}

// isRealDir reports whether path is a directory and no link to one.
func isRealDir(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}
