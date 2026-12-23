// check.go judges one finished block by its worker's transcript and by the files it left.

package rewriteengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Verdict is what Check found of one block.
type Verdict struct {
	// Reasons say why the block fails; a block with none passes.
	Reasons []string
	// PeakContext is the most context tokens the worker held, zero when no transcript of it was found.
	PeakContext int
}

// add adds a reason once.
func (v *Verdict) add(format string, args ...any) {
	if reason := fmt.Sprintf(format, args...); !slices.Contains(v.Reasons, reason) {
		v.Reasons = append(v.Reasons, reason)
	}
}

// Sources are what a block is checked against.
type Sources struct {
	// Worktree is the absolute path that the block's files start at.
	Worktree string
	// SessionDir is the absolute path the lead's session ran in.
	SessionDir  string
	Transcripts shuttleengine.TranscriptReader
	// Committed returns a file's last committed text, and whether it has one.
	Committed func(file string) ([]byte, bool, error)
}

// Check judges block, a block of plan, and changes nothing.
// When several workers had the block, the last one started counts.
func Check(plan Plan, block Block, sources Sources) (Verdict, error) {
	var verdict Verdict
	switch transcript, found, err := findWorker(plan, block, sources); {
	case err != nil:
		return Verdict{}, err
	case found:
		verdict.checkTranscript(transcript, block, sources.Worktree)
	default:
		verdict.add("no fresh subagent of a session in %s has a prompt that opens with %q", sources.SessionDir, openingLine(block.Name))
	}
	for _, file := range block.Files {
		if _, isSource := readerOf(file); !isSource {
			continue
		}
		before, committed, err := sources.Committed(file)
		if err != nil {
			return Verdict{}, err
		}
		after, err := os.ReadFile(filepath.Join(sources.Worktree, filepath.FromSlash(file)))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Verdict{}, err
		}
		if !committed || err != nil || !CommentsOnly(file, before, after) {
			verdict.add("%s: more than comments and docstrings changed", file)
		}
	}
	return verdict, nil
}

// findWorker returns the transcript of the block's last started worker, and whether there is one.
func findWorker(plan Plan, block Block, sources Sources) (shuttleengine.TranscriptRead, bool, error) {
	sessions, err := sources.Transcripts.LocateSessions(sources.SessionDir)
	if err != nil {
		return shuttleengine.TranscriptRead{}, false, err
	}
	var last shuttleengine.TranscriptRead
	for _, session := range sessions {
		// A file system stamps a file with a time that can lag the clock, so a session a little older than the plan counts.
		if session.Modified.Before(plan.Created.Add(-time.Minute)) {
			continue
		}
		read, err := sources.Transcripts.ReadSession(session)
		if err != nil {
			return shuttleengine.TranscriptRead{}, false, err
		}
		for _, worker := range read.Forks {
			if worker.FreshSubagent && worker.Started.After(plan.Created) && worker.Started.After(last.Started) &&
				len(worker.Entries) > 0 && strings.HasPrefix(strings.Join(worker.Entries[0].UserTexts, ""), openingLine(block.Name)) {
				last = worker
			}
		}
	}
	return last, last.FreshSubagent, nil
}

// checkTranscript adds what the worker's transcript shows against block, whose files start at worktree.
func (v *Verdict) checkTranscript(transcript shuttleengine.TranscriptRead, block Block, worktree string) {
	loaded, read, edited := map[string]bool{}, map[string]bool{}, false
	for _, entry := range transcript.Entries {
		// A message that used no token is the provider's own notice, such as of a lost connection, and ran on no model.
		if entry.Role != shuttleengine.EntryAssistant || entry.Usage != nil && *entry.Usage == (shuttleengine.MessageUsage{}) {
			continue
		}
		if !strings.Contains(entry.Model, block.Model) || entry.Effort != block.Effort {
			v.add("a message ran on %s at effort %q; want %s at effort %q", entry.Model, entry.Effort, block.Model, block.Effort)
		}
		if usage := entry.Usage; usage != nil {
			v.PeakContext = max(v.PeakContext, usage.Input+usage.CacheWrite+usage.CacheRead+usage.Output)
		}
		for _, call := range entry.ToolCalls {
			switch call.Kind {
			case shuttleengine.ToolSkill:
				loaded[call.Skill] = loaded[call.Skill] || !edited
			case shuttleengine.ToolFileRead:
				read[filepath.Clean(call.Path)] = true
			case shuttleengine.ToolFileEdit:
				edited = true
			}
		}
	}
	for _, skill := range block.Skills {
		if !loaded[skill] {
			v.add("the skill %s was not loaded before the first edit", skill)
		}
	}
	for _, file := range block.Files {
		if !read[filepath.Join(worktree, filepath.FromSlash(file))] && !read[filepath.FromSlash(file)] {
			v.add("%s: never read", file)
		}
	}
}
