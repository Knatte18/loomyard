// audit.go implements Claude's AuditForks.
// It reads the on-disk session transcript layout Claude Code itself maintains under ~/.claude/projects/<encoded-cwd>/.
// From it, it recovers mechanical facts about a fork-authorized run's subagents.
// A transcript's sibling .meta.json tells a fork from a subagent started with a fresh context.
// It also names the subagent that spawned it, whose tool calls the transcript replays as inherited history.
// All of this file's knowledge — the project directory's cwd-encoding scheme, the parent/fork
// transcript paths, and the JSONL message shape — is Claude-specific and stays contained here, per
// the Shuttle Provider-Seam Invariant;
// shuttleengine itself only ever sees the provider-invariant ForkAudit/ForkReport value types this
// file populates.

package claudeengine

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// AuditForks reports every subagent transcript of the session.
// It reads transcripts under the project directory of workdir, in the config directory the session was launched with.
// A missing subagents/ is not an error and gives zero forks.
// A missing parent transcript or unreadable subagent transcript is an error (audit incomplete).
// A subagent another subagent spawned carries that subagent's earlier tool calls as inherited history,
// so its report leaves out every tool call whose id its spawning transcript also holds;
// that spawning subagent's transcript missing or unreadable is an error too.
func (c *Claude) AuditForks(sessionID, workdir string) (shuttleengine.ForkAudit, error) {
	projectDir, err := c.sessionProjectDir(sessionID, workdir)
	if err != nil {
		return shuttleengine.ForkAudit{}, err
	}
	parentPath := filepath.Join(projectDir, sessionID+".jsonl")
	parent, err := auditParentTranscript(parentPath)
	if err != nil {
		return shuttleengine.ForkAudit{}, err
	}
	audit := shuttleengine.ForkAudit{
		Forks:              []shuttleengine.ForkReport{},
		SpawnCalls:         parent.spawnCalls,
		NamedSpawns:        parent.namedSpawns,
		NamedForkSpawns:    parent.namedForkSpawns,
		ParentWriteCalls:   parent.writeCalls,
		ParentWrites:       parent.writes,
		ParentBashCommands: parent.bashCommands,
	}

	subagentsDir := filepath.Join(projectDir, sessionID, subagentsDirName)
	entries, err := os.ReadDir(subagentsDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// The run never actually spawned a fork (or Claude has not yet
			// created the subagents/ directory) — a legitimate, zero-fork
			// finding, not a failure to complete the audit.
			return audit, nil
		}
		return shuttleengine.ForkAudit{}, fmt.Errorf("claudeengine: read subagents dir %q: %w", subagentsDir, err)
	}

	spawnerToolUseIDs := map[string]map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		transcriptPath := filepath.Join(subagentsDir, entry.Name())
		meta, metaFound := readSubagentMeta(transcriptPath)
		spawnerPath := ""
		inherited := parent.toolUseIDs
		if meta.ParentAgentID != "" {
			spawnerPath = filepath.Join(subagentsDir, subagentTranscriptPrefix+meta.ParentAgentID+".jsonl")
			inherited, err = subagentToolUseIDs(spawnerPath, spawnerToolUseIDs)
			if err != nil {
				return shuttleengine.ForkAudit{}, err
			}
		}
		report, err := auditForkTranscript(transcriptPath, meta, metaFound, inherited)
		if err != nil {
			return shuttleengine.ForkAudit{}, err
		}
		report.SpawnerTranscriptPath = spawnerPath
		audit.Forks = append(audit.Forks, report)
	}
	return audit, nil
}

// subagentToolUseIDs returns the tool_use ids in the subagent transcript at path.
// It reads each transcript once, keeping its ids in cache by path.
// Its error never matches fs.ErrNotExist.
func subagentToolUseIDs(path string, cache map[string]map[string]bool) (map[string]bool, error) {
	if ids, ok := cache[path]; ok {
		return ids, nil
	}
	ids := map[string]bool{}
	err := forEachTranscriptLine(path, func(line transcriptLine) {
		if line.Type == "assistant" {
			collectToolUseIDs(line, ids)
		}
	})
	if err != nil {
		// %v, not %w: a caller reads fs.ErrNotExist as the session's own transcript being absent from this machine,
		// and a missing spawner transcript is an incomplete audit instead.
		return nil, fmt.Errorf("claudeengine: read spawning subagent transcript %q: %v", path, err)
	}
	cache[path] = ids
	return ids, nil
}

// collectToolUseIDs adds the id of every tool_use block of line to ids.
func collectToolUseIDs(line transcriptLine, ids map[string]bool) {
	for _, block := range line.Message.Content {
		if block.Type == "tool_use" && block.ID != "" {
			ids[block.ID] = true
		}
	}
}

// claudeHomeDir resolves the home directory Claude Code uses for ~/.claude/projects/,
// honoring HOME before falling back to os.UserHomeDir() for platform-specific resolution.
func claudeHomeDir() (string, error) {
	if home := os.Getenv("HOME"); home != "" {
		return home, nil
	}
	return os.UserHomeDir()
}

// transcriptBlock is one entry of a transcript message's content array
// (tool_use or text). Only audited fields are modeled.
type transcriptBlock struct {
	Type  string         `json:"type"`
	ID    string         `json:"id"`
	Name  string         `json:"name"`
	Input map[string]any `json:"input"`
	Text  string         `json:"text"`
	// ToolUseID is carried by a tool_result block.
	ToolUseID string `json:"tool_use_id"`
}

// transcriptLine is one JSONL line of a Claude session transcript,
// with Type discriminating entry kinds and Message.Content carrying assistant blocks.
type transcriptLine struct {
	Type string `json:"type"`
	// CustomTitle is the session name carried by a `custom-title` line.
	CustomTitle string `json:"customTitle"`
	Message     struct {
		// ID is the API message id shared by every assistant entry Claude writes for one message, one entry per content block.
		ID      string            `json:"id"`
		Content []transcriptBlock `json:"content"`
	} `json:"message"`
}

// forEachTranscriptLine leniently decodes the transcript at path one JSONL line at a time.
// It calls visit with each decoded line, skipping blank lines and JSON errors.
// File open and read errors are not tolerated (the caller's job to classify).
//
// The file is streamed, never held whole, since a session transcript has no size limit.
func forEachTranscriptLine(path string, visit func(transcriptLine)) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	_, err = decodeTranscriptLines(file, func(line transcriptLine, _ bool) { visit(line) })
	return err
}

// decodeTranscriptLines leniently decodes source to EOF one JSONL line at a time.
// It skips blank lines and JSON errors.
// It calls visit with each decoded line and whether that line ended in a newline:
// only the last line can lack one, as when its session ended abnormally or its writer is mid-line.
// It returns the number of bytes up to and including the last newline it read,
// so a caller that resumes there reads an unterminated last line again once it is whole.
//
// bufio.Reader.ReadString is deliberate, and bufio.Scanner is deliberately NOT used: Scanner's
// 64 KiB default token cap would turn a single long transcript line (a large tool result, which is
// ordinary here) from "handled" into an error.
func decodeTranscriptLines(source io.Reader, visit func(line transcriptLine, terminated bool)) (int64, error) {
	reader := bufio.NewReader(source)
	var consumed int64
	for {
		raw, readErr := reader.ReadString('\n')
		terminated := strings.HasSuffix(raw, "\n")
		if terminated {
			consumed += int64(len(raw))
		}
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			var line transcriptLine
			if json.Unmarshal([]byte(trimmed), &line) == nil {
				visit(line, terminated)
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return consumed, nil
			}
			return consumed, readErr
		}
	}
}

// writePath extracts a write block's target: file_path first, then NotebookEdit's notebook_path.
func writePath(block transcriptBlock) string {
	if filePath, _ := block.Input["file_path"].(string); filePath != "" {
		return filePath
	}
	notebookPath, _ := block.Input["notebook_path"].(string)
	return notebookPath
}

// parentTranscriptFacts is what the audit reads from the parent session's own transcript.
type parentTranscriptFacts struct {
	// spawnCalls counts Agent tool_use blocks, and namedSpawns those with a non-empty name.
	spawnCalls  int
	namedSpawns int
	// namedForkSpawns counts the named spawns whose subagent_type is the fork type.
	namedForkSpawns int
	// writeCalls counts Write/Edit/NotebookEdit blocks; writes holds the paths of those with one.
	writeCalls int
	writes     []string
	// bashCommands holds every Bash command, in transcript order.
	bashCommands []string
	// toolUseIDs holds the id of every tool_use block, the calls a subagent's inherited history can replay.
	toolUseIDs map[string]bool
}

// auditParentTranscript reads the parent session's transcript at path into its facts.
func auditParentTranscript(path string) (parentTranscriptFacts, error) {
	facts := parentTranscriptFacts{toolUseIDs: map[string]bool{}}
	err := forEachTranscriptLine(path, func(line transcriptLine) {
		if line.Type != "assistant" {
			return
		}
		collectToolUseIDs(line, facts.toolUseIDs)
		for _, block := range line.Message.Content {
			if block.Type != "tool_use" {
				continue
			}
			switch block.Name {
			case "Agent":
				facts.spawnCalls++
				if name, _ := block.Input["name"].(string); name != "" {
					facts.namedSpawns++
					if subagentType, _ := block.Input["subagent_type"].(string); subagentType == forkSubagentType {
						facts.namedForkSpawns++
					}
				}
			case "Write", "Edit", "NotebookEdit":
				facts.writeCalls++
				// NotebookEdit carries its path under notebook_path, not file_path.
				if filePath := writePath(block); filePath != "" {
					facts.writes = append(facts.writes, filePath)
				}
			case "Bash":
				if cmd, _ := block.Input["command"].(string); cmd != "" {
					facts.bashCommands = append(facts.bashCommands, cmd)
				}
			}
		}
	})
	if err != nil {
		return parentTranscriptFacts{}, fmt.Errorf("claudeengine: read parent transcript %q: %w", path, err)
	}
	return facts, nil
}

// subagentMeta is what Claude Code records in the .meta.json beside a subagent's transcript.
type subagentMeta struct {
	// ToolUseID is the parent's Agent tool_use id that spawned the subagent.
	ToolUseID string `json:"toolUseId"`
	// AgentType is the subagent type the spawn named, forkSubagentType for a fork.
	AgentType string `json:"agentType"`
	// IsFork is true for a fork, which inherits the parent's context.
	IsFork bool `json:"isFork"`
	// ParentAgentID is the agent id of the subagent that spawned this one, empty when the session itself spawned it.
	ParentAgentID string `json:"parentAgentId"`
}

// readSubagentMeta reads the .meta.json beside the subagent transcript at transcriptPath.
// It reports false when the file is missing or unparseable.
func readSubagentMeta(transcriptPath string) (subagentMeta, bool) {
	data, err := os.ReadFile(strings.TrimSuffix(transcriptPath, ".jsonl") + ".meta.json")
	if err != nil {
		return subagentMeta{}, false
	}
	var meta subagentMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return subagentMeta{}, false
	}
	return meta, true
}

// isFreshSubagent reports whether the subagent whose .meta.json read as meta was started with a fresh context.
// It holds only on positive evidence:
// a parsed .meta.json that names a subagent type other than the fork type and does not flag a fork.
// A subagent whose .meta.json is missing, unparseable or records no kind is a fork.
func isFreshSubagent(meta subagentMeta, metaFound bool) bool {
	return metaFound && !meta.IsFork && meta.AgentType != "" && meta.AgentType != forkSubagentType
}

// auditForkTranscript reads one subagent's transcript into a ForkReport,
// extracting ToolCalls, AgentCalls, WriteCalls, BashCommands, and ReportReturned
// (whether the final assistant message carried a text block).
// meta and metaFound are what readSubagentMeta read beside the transcript.
// A tool call whose id is in inherited, the ids its spawning transcript holds, is inherited history and is left out.
// A transcript reads as a fresh subagent only on positive evidence:
// a parsed .meta.json that names a subagent type other than the fork type and does not flag a fork.
// A transcript whose .meta.json is missing, unparseable or records no kind reads as a fork.
func auditForkTranscript(path string, meta subagentMeta, metaFound bool, inherited map[string]bool) (shuttleengine.ForkReport, error) {
	// The parent's own spawning Agent call is replayed as the fork
	// transcript's inherited-context boundary entry; counting it would flag
	// every legitimate fork as a nested-Agent violation, so it is excluded by
	// its tool_use id (from the sibling .meta.json).
	spawnToolUseID := meta.ToolUseID

	report := shuttleengine.ForkReport{
		TranscriptPath: path,
		ToolCalls:      map[string]int{},
		FreshSubagent:  isFreshSubagent(meta, metaFound),
	}
	reportReturned := false
	err := forEachTranscriptLine(path, func(line transcriptLine) {
		if line.Type != "assistant" {
			return
		}
		// Overwritten (not OR-ed) on every assistant-type line, so this ends
		// up holding the LAST such message's hasText value — the "final
		// assistant message" ReportReturned actually means, not "any
		// assistant message ever had text".
		hasText := false
		for _, block := range line.Message.Content {
			switch block.Type {
			case "tool_use":
				if (spawnToolUseID != "" && block.ID == spawnToolUseID) || inherited[block.ID] {
					// The parent's spawning call or inherited history, not something this fork did.
					continue
				}
				report.ToolCalls[block.Name]++
				switch block.Name {
				case "Agent":
					report.AgentCalls++
				case "Write", "Edit", "NotebookEdit":
					report.WriteCalls++
					// Mirror auditParentTranscript's path extraction: file_path
					// first, notebook_path fallback, and a pathless block still
					// counts above without contributing an entry.
					if filePath := writePath(block); filePath != "" {
						report.WritePaths = append(report.WritePaths, filePath)
					}
				case "Bash":
					if cmd, _ := block.Input["command"].(string); cmd != "" {
						report.BashCommands = append(report.BashCommands, cmd)
					}
				}
			case "text":
				if block.Text != "" {
					hasText = true
				}
			}
		}
		reportReturned = hasText
	})
	if err != nil {
		return shuttleengine.ForkReport{}, fmt.Errorf("claudeengine: read subagent transcript %q: %w", path, err)
	}
	report.ReportReturned = reportReturned

	return report, nil
}
