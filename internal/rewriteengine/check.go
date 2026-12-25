// check.go judges one finished block by the transcripts of its worker and reviewer and by the files they left.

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

// Verdict is what the check of one block found.
type Verdict struct {
	// Reasons say why the block fails; a block with none passes.
	Reasons []string
	// Notes say which files were not formatted, and why; they fail no block.
	Notes []string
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
	// Format rewrites the files in place to their languages' canonical formatting.
	// It returns a note for each file or group of files it could not format.
	Format func(files []string) (notes []string)
}

// Check judges block, a block of plan.
// It formats each source file of the block whose code is as committed, whether the block passes or not.
// A file whose formatting would change code is left as it is.
// When several workers or reviewers had the block, the last one started counts.
// A block with a review passes only when its reviewer started after its worker.
func Check(plan Plan, block Block, sources Sources) (Verdict, error) {
	var verdict Verdict
	workerLine, reviewerLine := openingLine(block.Name), reviewOpeningLine(block.Name)
	agents, err := lastStarted(plan, sources, workerLine, reviewerLine)
	if err != nil {
		return Verdict{}, err
	}
	worker, found := agents[workerLine]
	if found {
		files := withPromptFile(block.PromptFile, block.Files)
		duty := duty{role: "worker", model: block.Model, effort: block.Effort, skills: block.Skills, files: files}
		verdict.PeakContext = verdict.checkTranscript(worker, duty, sources.Worktree)
	} else {
		verdict.add("no fresh subagent of a session in %s has a prompt that opens with %q", sources.SessionDir, workerLine)
	}
	if review := block.Review; review != nil {
		reviewer, found := agents[reviewerLine]
		if found && reviewer.Started.After(worker.Started) {
			files := append(withPromptFile(review.PromptFile, block.Files), review.Diff)
			duty := duty{role: "reviewer", model: review.Model, effort: review.Effort, skills: block.Skills, files: files}
			verdict.checkTranscript(reviewer, duty, sources.Worktree)
		} else {
			verdict.add("no reviewer started after the worker: no later fresh subagent has a prompt that opens with %q", reviewerLine)
		}
	}
	if err := verdict.checkSourceFiles(block.Files, sources); err != nil {
		return Verdict{}, err
	}
	return verdict, nil
}

// withPromptFile returns a new list of promptFile, unless it is empty, and then files.
func withPromptFile(promptFile string, files []string) []string {
	// A plan stored by an earlier build names no prompt file.
	if promptFile == "" {
		return slices.Clone(files)
	}
	return append([]string{promptFile}, files...)
}

// checkSourceFiles adds a reason for each source file among files whose code changed, and formats the others.
func (v *Verdict) checkSourceFiles(files []string, sources Sources) error {
	var rewritten []string
	texts := map[string][]byte{}
	for _, file := range files {
		if _, isSource := readerOf(file); !isSource {
			continue
		}
		before, committed, err := sources.Committed(file)
		if err != nil {
			return err
		}
		after, err := os.ReadFile(sources.pathOf(file))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if !committed || err != nil || !CommentsOnly(file, before, after) {
			v.add("%s: more than comments and docstrings changed", file)
			continue
		}
		rewritten = append(rewritten, file)
		texts[file] = after
	}
	if len(rewritten) == 0 {
		return nil
	}
	v.Notes = append(v.Notes, sources.Format(rewritten)...)
	for _, file := range rewritten {
		formatted, err := os.ReadFile(sources.pathOf(file))
		if err != nil {
			return err
		}
		if CommentsOnly(file, texts[file], formatted) {
			continue
		}
		if err := os.WriteFile(sources.pathOf(file), texts[file], 0o644); err != nil {
			return err
		}
		v.Notes = append(v.Notes, file+": its formatter would change code, so the file was left as it was")
	}
	return nil
}

// pathOf returns the absolute path of file, a slash-separated path that starts at the worktree.
func (s Sources) pathOf(file string) string {
	return filepath.Join(s.Worktree, filepath.FromSlash(file))
}

// lastStarted returns, by opening line, the transcript of the last fresh subagent started after plan was made
// whose prompt opens with that line.
// A line no such subagent's prompt opens with has no transcript.
func lastStarted(plan Plan, sources Sources, openingLines ...string) (map[string]shuttleengine.TranscriptRead, error) {
	sessions, err := sources.Transcripts.LocateSessions(sources.SessionDir)
	if err != nil {
		return nil, err
	}
	last := map[string]shuttleengine.TranscriptRead{}
	for _, session := range sessions {
		// A file system stamps a file with a time that can lag the clock, so a session a little older than the plan counts.
		if session.Modified.Before(plan.Created.Add(-time.Minute)) {
			continue
		}
		read, err := sources.Transcripts.ReadSession(session)
		if err != nil {
			return nil, err
		}
		for _, agent := range read.Forks {
			if !agent.FreshSubagent || !agent.Started.After(plan.Created) || len(agent.Entries) == 0 {
				continue
			}
			prompt := strings.Join(agent.Entries[0].UserTexts, "")
			for _, line := range openingLines {
				if strings.HasPrefix(prompt, line) && agent.Started.After(last[line].Started) {
					last[line] = agent
				}
			}
		}
	}
	return last, nil
}

// duty is what one agent of a block was to do.
type duty struct {
	// role names the agent in a reason.
	role, model, effort string
	// skills were to be loaded before its first edit.
	skills []string
	// files were to be read, each by an absolute path or one that starts at the worktree.
	files []string
}

// checkTranscript adds what the transcript of an agent with that duty shows against it
// and returns the most context tokens the agent held.
func (v *Verdict) checkTranscript(transcript shuttleengine.TranscriptRead, duty duty, worktree string) (peak int) {
	loaded, read, edited := map[string]bool{}, map[string]bool{}, false
	for _, entry := range transcript.Entries {
		// A message that used no token is the provider's own notice, such as of a lost connection, and ran on no model.
		if entry.Role != shuttleengine.EntryAssistant || entry.Usage != nil && *entry.Usage == (shuttleengine.MessageUsage{}) {
			continue
		}
		if !strings.Contains(entry.Model, duty.model) || entry.Effort != duty.effort {
			v.add("a message of the %s ran on %s at effort %q; want %s at effort %q", duty.role, entry.Model, entry.Effort, duty.model, duty.effort)
		}
		if usage := entry.Usage; usage != nil {
			peak = max(peak, usage.Input+usage.CacheWrite+usage.CacheRead+usage.Output)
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
	for _, skill := range duty.skills {
		if !loaded[skill] {
			v.add("the %s did not load the skill %s before its first edit", duty.role, skill)
		}
	}
	for _, file := range duty.files {
		if !read[filepath.Join(worktree, filepath.FromSlash(file))] && !read[filepath.FromSlash(file)] {
			v.add("the %s never read %s", duty.role, file)
		}
	}
	return peak
}
