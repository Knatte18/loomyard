// spec.go builds the reflection agent's prompt and shuttleengine.Spec over the friction notes of several runs.
// It also holds the scan of a runs directory, which finds those notes and the slug each came from.

package frictionengine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// reflectionStencilName is the registered name of the reflection agent's prompt.
const reflectionStencilName = "friction-template-reflection"

// ReflectionRole is the agent-name role of the reflection agent's strand.
const ReflectionRole = "friction"

// Note is one friction note in a runs directory: the slug of the run that wrote it and its file name.
type Note struct {
	Slug string
	Name string
}

// ScanRuns returns every note under runsDir, a directory that holds one subdirectory per run slug.
// A note is a regular file directly in a slug's subdirectory whose name ends in the note extension;
// the scan so passes over a copy's temp name, whose copy may be partial.
// The notes come sorted by slug, then by name.
// An absent runsDir holds no notes.
func ScanRuns(runsDir string) ([]Note, error) {
	slugs, err := os.ReadDir(runsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("frictionengine: read runs directory %s: %w", runsDir, err)
	}
	var notes []Note
	for _, slug := range slugs {
		if !slug.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(runsDir, slug.Name()))
		if err != nil {
			return nil, fmt.Errorf("frictionengine: read run directory %s: %w", filepath.Join(runsDir, slug.Name()), err)
		}
		for _, entry := range entries {
			if entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), friction.NoteExtension) {
				notes = append(notes, Note{Slug: slug.Name(), Name: entry.Name()})
			}
		}
	}
	slices.SortFunc(notes, func(a, b Note) int {
		if bySlug := strings.Compare(a.Slug, b.Slug); bySlug != 0 {
			return bySlug
		}
		return strings.Compare(a.Name, b.Name)
	})
	return notes, nil
}

// PromptInput carries what the reflection stencil's markers are filled from.
type PromptInput struct {
	// RunsDir is the directory the agent reads the notes from, one subdirectory per run slug.
	RunsDir string
	// Notes are the notes under RunsDir, listed in the prompt under one heading per slug in the order given.
	Notes []Note
	// ReportPath is the one file the agent writes.
	ReportPath string
	// IssueCommand is the lym command the agent hands each issue over with, such as `lym selfreport create`.
	IssueCommand string
	// Parent is the name of the session the agent escalates to, empty for the no-parent variant.
	Parent string
}

// ReflectionPrompt composes the reflection agent's launch prompt for the engine named engine,
// from the reflection stencil that stands in stencilsDir at call time, with its markers filled from in.
// The edit directive in it is the copy for engine, so the prompt suits the engine the agent runs on.
func ReflectionPrompt(stencilsDir, engine string, in PromptInput) (string, error) {
	template, err := stencilstore.ReadForEngine(stencilsDir, engine, reflectionStencilName)
	if err != nil {
		return "", fmt.Errorf("frictionengine: reflection prompt: read stencil %q: %w", reflectionStencilName, err)
	}
	directive, err := parentdirective.Directive(stencilsDir, in.Parent, false)
	if err != nil {
		return "", err
	}
	editDirective, err := editdirective.Directive(stencilsDir, engine)
	if err != nil {
		return "", err
	}
	prompt, err := stencil.Fill(template, map[string]string{
		"friction_dir":             in.RunsDir,
		"report_path":              in.ReportPath,
		"issue_command":            in.IssueCommand,
		"note_list":                renderNoteList(in.Notes),
		parentdirective.MarkerName: directive,
		editdirective.MarkerName:   editDirective,
	})
	if err != nil {
		return "", fmt.Errorf("frictionengine: reflection prompt: fill stencil %q: %w", reflectionStencilName, err)
	}
	return string(prompt), nil
}

// renderNoteList renders notes as one markdown heading per slug, each followed by a bullet per note file name.
// The slugs come in the order of their first note.
func renderNoteList(notes []Note) string {
	var list strings.Builder
	for i, note := range notes {
		if i == 0 || notes[i-1].Slug != note.Slug {
			if i > 0 {
				list.WriteString("\n")
			}
			fmt.Fprintf(&list, "### `%s`\n\n", note.Slug)
		}
		fmt.Fprintf(&list, "- %s\n", note.Name)
	}
	return strings.TrimSuffix(list.String(), "\n")
}

// ReflectionSpec composes the shuttle spec the reflection agent launches from.
// PromptEngine is engine, the engine the prompt was rendered for, which must be the one model resolves to.
// OutputFiles holds reportPath alone, and ConfigRole is the friction role, for its skills in agents.yaml.
// Segment is the coordinator, since the agent works for the hub rather than for one run.
// The agent is autonomous: no operator is present, and it has nothing to fan out over.
func ReflectionSpec(prompt, reportPath, engine string, model shuttleengine.ModelChoice, timeout time.Duration) shuttleengine.Spec {
	return shuttleengine.Spec{
		Prompt:       prompt,
		PromptEngine: engine,
		ConfigRole:   agentconfig.RoleFriction,
		OutputFiles:  []string{reportPath},
		ModelChoice:  model,
		Timeout:      timeout,
		Role:         ReflectionRole,
		Segment:      segmentcolor.Coordinator,
	}
}
