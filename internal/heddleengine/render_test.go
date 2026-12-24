// render_test.go drives Render, Show and Passages over temporary directories.
// They stand in for a worktree's anchor, its scratch directory and the Bolt checkout.

package heddleengine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// observeWindow is how long a test watches a blocked render stay blocked.
const observeWindow = 50 * time.Millisecond

// renderFixture holds the directories a render works over, and the exclude list a seeded worktree holds.
type renderFixture struct {
	anchor   string
	scratch  string
	bolt     string
	excluded []string
}

// newRenderFixture returns a fixture over new temporary directories, with store saved in the Bolt checkout.
// Its exclude list is the one a seeded worktree holds.
func newRenderFixture(t *testing.T, store Store) renderFixture {
	t.Helper()
	fixture := renderFixture{
		anchor:   t.TempDir(),
		scratch:  t.TempDir(),
		bolt:     t.TempDir(),
		excluded: []string{"CLAUDE.local.md", "AGENTS.override.md", ".heddle", ClaudeSettingsFile, BoardPolicySkillFile},
	}
	saveStore(t, fixture.bolt, store)
	return fixture
}

// request returns a render request over the fixture, limited to the targets in only when any are given.
func (f renderFixture) request(only ...string) RenderRequest {
	return RenderRequest{Anchor: f.anchor, ScratchDir: f.scratch, BoltDir: f.bolt, Excluded: f.excluded, Only: only}
}

// writeAnchor writes content to the file at the slash-separated path rel under the anchor,
// and creates the directories the path needs.
func (f renderFixture) writeAnchor(t *testing.T, rel, content string) {
	t.Helper()
	path := filepath.Join(f.anchor, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// readAnchor returns the content of the file at the slash-separated path rel under the anchor.
func (f renderFixture) readAnchor(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.anchor, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

// anchorHas reports whether anything exists at the slash-separated path rel under the anchor.
func (f renderFixture) anchorHas(rel string) bool {
	_, err := os.Lstat(filepath.Join(f.anchor, filepath.FromSlash(rel)))
	return err == nil
}

// claudeFileWant returns the CLAUDE.local.md a render writes.
// The file holds the marker, the imports when they are non-empty, and the shipped layer's section.
// It ends with the repository's texts under their heading when any are given.
func claudeFileWant(imports string, texts ...string) string {
	return fileTargetWant("claude-file", imports, texts...)
}

// codexFileWant returns the AGENTS.override.md a render writes.
// The file holds the marker, the anchor's opening file text when it is non-empty, and the shipped layer's section.
// It ends with the repository's texts under their heading when any are given.
func codexFileWant(opening string, texts ...string) string {
	return fileTargetWant("codex-file", opening, texts...)
}

// fileTargetWant returns the file a render writes for target at an anchor that lies in no repository.
// opening follows the marker when it is non-empty.
// The file ends with the repository's texts under their heading when any are given.
// The shipped section holds every shipped entry aimed at target or at agents-file that carries no condition.
// Such an anchor tracks no file a condition asks for.
func fileTargetWant(target, opening string, texts ...string) string {
	parts := []string{Marker}
	if opening != "" {
		parts = append(parts, opening)
	}
	parts = append(parts, shippedHeading)
	for _, entry := range shippedStore.Ordered() {
		if entry.When != nil {
			continue
		}
		if slices.Contains(entry.Targets, target) || slices.Contains(entry.Targets, "agents-file") {
			parts = append(parts, entry.Text)
		}
	}
	if len(texts) > 0 {
		parts = append(append(parts, repositoryHeading), texts...)
	}
	return strings.Join(parts, "\n\n") + "\n"
}

// writeHeddleConfig writes content as the hub's heddle.yaml in the Bolt checkout at bolt.
func writeHeddleConfig(t *testing.T, bolt, content string) {
	t.Helper()
	path := configengine.ConfigFile(bolt, configModule)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// entryFor builds an entry aimed at one or more targets.
func entryFor(slug, text string, order int, targets ...string) Entry {
	return Entry{Slug: slug, Text: text, Order: order, Targets: targets}
}

// renderOutcome is what a render running in a goroutine returned.
type renderOutcome struct {
	report Report
	err    error
}

// renderInBackground starts the render and returns the channel its outcome arrives on.
func renderInBackground(r Renderer, req RenderRequest) <-chan renderOutcome {
	done := make(chan renderOutcome, 1)
	go func() {
		report, err := r.Render(req)
		done <- renderOutcome{report, err}
	}()
	return done
}

// requireStillBlocked fails when the render finishes within a short observation window.
func requireStillBlocked(t *testing.T, done <-chan renderOutcome) {
	t.Helper()
	select {
	case outcome := <-done:
		t.Fatalf("render finished while its lock was held: %+v", outcome)
	case <-time.After(observeWindow):
	}
}

// requireFinished waits for the render and fails on an error.
func requireFinished(t *testing.T, done <-chan renderOutcome) Report {
	t.Helper()
	select {
	case outcome := <-done:
		if outcome.err != nil {
			t.Fatalf("Render() = %v", outcome.err)
		}
		return outcome.report
	case <-time.After(30 * time.Second):
		t.Fatal("render did not finish: it is still waiting on a lock")
		return Report{}
	}
}

// mustRender renders over f, limited to the targets in only when any are given, and fails on an error.
func mustRender(t *testing.T, f renderFixture, only ...string) Report {
	t.Helper()
	report, err := Renderer{}.Render(f.request(only...))
	if err != nil {
		t.Fatalf("Render() = %v", err)
	}
	return report
}

// useShippedLayer replaces the package's shipped layer with the entries in json until the test ends.
func useShippedLayer(t *testing.T, json string) {
	t.Helper()
	previous := shippedStore
	shippedStore = decodeShipped([]byte(json))
	t.Cleanup(func() { shippedStore = previous })
}

// TestShowAndPassagesReadTheShippedLayerFirst is not parallel: it replaces shippedStore, which every render reads.
//
//testtiming:keep pins the Show and Passages output of a prompt target under a shipped entry with the lym override on and off, which TestRender and TestOverrides do not assert
func TestShowAndPassagesReadTheShippedLayerFirst(t *testing.T) {
	tiergate.Require(t, 0)
	useShippedLayer(t, `{"entries": [
  {"slug": "ship-file", "text": "shipped file text", "order": 10, "targets": ["claude-file"]},
  {"slug": "ship-prompt", "text": "shipped prompt", "order": 5, "targets": ["claude-prompt"]}
]}`)
	repository := Store{Entries: []Entry{entryFor("mine", "repository prompt", 1, "claude-prompt")}}

	tests := []struct {
		name         string
		config       string
		override     string
		wantPrompt   string
		wantFileText string
	}{
		{"NoOverride", "", "", "shipped prompt\n\nrepository prompt", "shipped file text"},
		{"OverrideOn", LymOverrideKey + ": true\n", "tuned prompt", "tuned prompt\n\nrepository prompt", "tuned file text"},
		{"OverrideOff", LymOverrideKey + ": false\n", "tuned prompt", "shipped prompt\n\nrepository prompt", "shipped file text"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRenderFixture(t, repository)
			if tt.config != "" {
				writeHeddleConfig(t, f.bolt, tt.config)
			}
			if tt.override != "" {
				var overrides Store
				if err := overrides.SetOverride("ship-prompt", tt.override); err != nil {
					t.Fatal(err)
				}
				if err := overrides.SetOverride("ship-file", strings.Replace(tt.override, "prompt", "file text", 1)); err != nil {
					t.Fatal(err)
				}
				if err := SaveOverrides(f.bolt, overrides); err != nil {
					t.Fatal(err)
				}
			}
			r := Renderer{}

			shown, err := r.Show(f.bolt, "claude-prompt", f.anchor)
			if err != nil || shown != tt.wantPrompt {
				t.Errorf("Show(claude-prompt) = %q, %v; want %q", shown, err, tt.wantPrompt)
			}
			passages, err := r.Passages(f.bolt, f.anchor, "claude", "")
			if want := strings.Split(tt.wantPrompt, "\n\n"); err != nil || !slices.Equal(passageTexts(passages), want) {
				t.Errorf("Passages(claude) = %q, %v; want %q", passages, err, want)
			}
			shown, err = r.Show(f.bolt, "claude-file", f.anchor)
			if want := strings.Join([]string{Marker, shippedHeading, tt.wantFileText}, "\n\n") + "\n"; err != nil || shown != want {
				t.Errorf("Show(claude-file) = %q, %v; want %q", shown, err, want)
			}
		})
	}
}

// shippedOrchRulesText returns the text of the shipped orch rules entry, which every orch session's passages open with.
func shippedOrchRulesText(t *testing.T) string {
	t.Helper()
	entry, found := shippedStore.Get("lym-orch-rules")
	if !found {
		t.Fatal("the shipped layer holds no lym-orch-rules entry")
	}
	return entry.Text
}

// passageTexts returns the text of each passage in order.
func passageTexts(passages []Passage) []string {
	var texts []string
	for _, passage := range passages {
		texts = append(texts, passage.Text)
	}
	return texts
}

// TestRenderer_EntryKeys is not parallel: it replaces shippedStore, which every render reads.
// It pins each passage's slug and engine key from Passages and FileEntries:
// a single-engine target keys its entry to the engine, and a shared or engine-neutral target leaves the key empty.
func TestRenderer_EntryKeys(t *testing.T) {
	tiergate.Require(t, 0)
	useShippedLayer(t, `{"entries": []}`)
	f := newRenderFixture(t, Store{Entries: []Entry{
		entryFor("claude-only", "claude prompt", 1, "claude-prompt"),
		entryFor("codex-only", "codex prompt", 2, "codex-prompt"),
		entryFor("orch-only", "orch prompt", 3, "orch-prompt"),
		entryFor("shared", "shared prompt", 4, "agents-prompt"),
		entryFor("double", "double prompt", 5, "agents-prompt", "claude-prompt"),
		entryFor("claude-file", "claude file", 6, "claude-file"),
		entryFor("codex-file", "codex file", 7, "codex-file"),
		entryFor("shared-file", "shared file", 8, "agents-file"),
	}})
	r := Renderer{}
	tests := []struct {
		name string
		got  func() ([]Passage, error)
		want []Passage
	}{
		{
			"PassagesClaude", func() ([]Passage, error) { return r.Passages(f.bolt, f.anchor, "claude", "") },
			[]Passage{{"claude-only", "claude prompt", "claude"}, {"shared", "shared prompt", ""}, {"double", "double prompt", ""}},
		},
		{
			"PassagesCodex", func() ([]Passage, error) { return r.Passages(f.bolt, f.anchor, "codex", "") },
			[]Passage{{"codex-only", "codex prompt", "codex"}, {"shared", "shared prompt", ""}, {"double", "double prompt", ""}},
		},
		{
			"PassagesClaudeOrch", func() ([]Passage, error) { return r.Passages(f.bolt, f.anchor, "claude", "orch") },
			[]Passage{{"claude-only", "claude prompt", "claude"}, {"orch-only", "orch prompt", ""}, {"shared", "shared prompt", ""}, {"double", "double prompt", ""}},
		},
		{
			"FileEntriesClaude", func() ([]Passage, error) { return r.FileEntries(f.bolt, f.anchor, "claude") },
			[]Passage{{"claude-file", "claude file", "claude"}, {"shared-file", "shared file", ""}},
		},
		{
			"FileEntriesCodex", func() ([]Passage, error) { return r.FileEntries(f.bolt, f.anchor, "codex") },
			[]Passage{{"codex-file", "codex file", "codex"}, {"shared-file", "shared file", ""}},
		},
		{"FileEntriesUnknownEngine", func() ([]Passage, error) { return r.FileEntries(f.bolt, f.anchor, "gemini") }, nil},
		{"FileEntriesNoEngine", func() ([]Passage, error) { return r.FileEntries(f.bolt, f.anchor, "") }, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.got()
			if err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("%s = %v, %v; want %v", tt.name, got, err, tt.want)
			}
		})
	}
}

// TestRenderRemovesAStaleMarkedRenderEvenOffExcluded is not parallel: it replaces shippedStore, which every render reads.
// The real shipped layer holds text for every file target, so only an empty one leaves a target with no entry.
func TestRenderRemovesAStaleMarkedRenderEvenOffExcluded(t *testing.T) {
	tiergate.Require(t, 0)
	useShippedLayer(t, `{"entries": []}`)
	f := newRenderFixture(t, Store{})
	f.excluded = nil
	f.writeAnchor(t, "AGENTS.override.md", Marker+"\n\nold\n")
	report := mustRender(t, f)
	if f.anchorHas("AGENTS.override.md") || !slices.Equal(report.Removed, []string{"AGENTS.override.md"}) {
		t.Errorf("stale render kept or not reported: removed %v", report.Removed)
	}
}

func TestRender(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	claudeStore := Store{Entries: []Entry{
		entryFor("second", "two", 2, "claude-file"),
		entryFor("first", "one", 1, "claude-file"),
	}}

	t.Run("ClaudeFileJoinsEntriesInOrderIntoItsFileAlone", func(t *testing.T) {
		t.Parallel()
		f := newRenderFixture(t, claudeStore)
		report := mustRender(t, f)
		if want := claudeFileWant("", "one", "two"); f.readAnchor(t, "CLAUDE.local.md") != want {
			t.Errorf("CLAUDE.local.md = %q; want %q", f.readAnchor(t, "CLAUDE.local.md"), want)
		}
		if want := codexFileWant(""); f.readAnchor(t, "AGENTS.override.md") != want {
			t.Errorf("AGENTS.override.md = %q; want %q, the shipped section alone", f.readAnchor(t, "AGENTS.override.md"), want)
		}
		if want := []string{"CLAUDE.local.md", "AGENTS.override.md", ClaudeSettingsFile, BoardPolicySkillFile}; !slices.Equal(report.Written, want) || len(report.Warnings) != 0 {
			t.Errorf("report = %+v; want %v written", report, want)
		}
		if f.anchorHas(".heddle") {
			t.Error(".heddle left behind")
		}
	})

	t.Run("SkillTargetOpensWithItsFrontmatterAndKeepsTheHubsRulesLast", func(t *testing.T) {
		t.Parallel()
		f := newRenderFixture(t, Store{Entries: []Entry{entryFor("motif-rule", "## Motifs\n\nPropose a motif only for three or more tasks.", 10, "board-policy-skill")}})
		mustRender(t, f)
		policy, _ := shippedStore.Get(BoardPolicySlug)
		frontmatter := "---\nname: board-policy\ndescription: " + boardPolicySkillDescription + "\n---"
		want := strings.Join([]string{frontmatter, Marker, shippedHeading, policy.Text, repositoryHeading, "## Motifs\n\nPropose a motif only for three or more tasks."}, "\n\n") + "\n"
		if got := f.readAnchor(t, BoardPolicySkillFile); got != want {
			t.Errorf("%s = %q; want %q", BoardPolicySkillFile, got, want)
		}

		saveStore(t, f.bolt, Store{})
		report := mustRender(t, f)
		want = strings.Join([]string{frontmatter, Marker, shippedHeading, policy.Text}, "\n\n") + "\n"
		if got := f.readAnchor(t, BoardPolicySkillFile); got != want || len(report.Warnings) != 0 {
			t.Errorf("re-rendered %s = %q, warnings %v; want %q and no warning", BoardPolicySkillFile, got, report.Warnings, want)
		}

		f.writeAnchor(t, BoardPolicySkillFile, "---\nname: board-policy\n---\n\nmine\n")
		report = mustRender(t, f)
		if got := f.readAnchor(t, BoardPolicySkillFile); got != "---\nname: board-policy\n---\n\nmine\n" || !slices.Contains(report.Unwritten, BoardPolicySkillFile) {
			t.Errorf("unmarked %s = %q, unwritten %v; want it left alone and reported", BoardPolicySkillFile, got, report.Unwritten)
		}
	})

	t.Run("AgentsFileRendersIntoBothFiles", func(t *testing.T) {
		t.Parallel()
		f := newRenderFixture(t, Store{Entries: []Entry{
			entryFor("shared", "shared text", 1, "agents-file"),
			entryFor("claude", "claude text", 2, "claude-file"),
			entryFor("codex", "codex text", 3, "codex-file"),
		}})
		f.writeAnchor(t, "AGENTS.md", "repository rules\n")
		mustRender(t, f)
		if want := claudeFileWant("@AGENTS.md", "shared text", "claude text"); f.readAnchor(t, "CLAUDE.local.md") != want {
			t.Errorf("CLAUDE.local.md = %q; want %q", f.readAnchor(t, "CLAUDE.local.md"), want)
		}
		if want := codexFileWant("repository rules", "shared text", "codex text"); f.readAnchor(t, "AGENTS.override.md") != want {
			t.Errorf("AGENTS.override.md = %q; want %q", f.readAnchor(t, "AGENTS.override.md"), want)
		}
	})

	t.Run("ClaudeFileImportsAgentsFiles", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			files []string
			want  string
		}{
			{"RootAgents", []string{"AGENTS.md"}, "@AGENTS.md"},
			{"ClaudeDirAgents", []string{".claude/AGENTS.md"}, "@.claude/AGENTS.md"},
			{"BothAgents", []string{"AGENTS.md", ".claude/AGENTS.md"}, "@AGENTS.md\n@.claude/AGENTS.md"},
			{"RootClaude", []string{"AGENTS.md", "CLAUDE.md"}, ""},
			{"ClaudeDirClaude", []string{"AGENTS.md", ".claude/CLAUDE.md"}, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newRenderFixture(t, Store{Entries: []Entry{entryFor("only", "text", 1, "claude-file")}})
				for _, rel := range tt.files {
					f.writeAnchor(t, rel, "base\n")
				}
				mustRender(t, f)
				if want := claudeFileWant(tt.want, "text"); f.readAnchor(t, "CLAUDE.local.md") != want {
					t.Errorf("CLAUDE.local.md = %q; want %q", f.readAnchor(t, "CLAUDE.local.md"), want)
				}
			})
		}
	})

	t.Run("CodexFileOpensWithRootAgentsAndNeverCarriesClaudeMd", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			files map[string]string
			want  string
		}{
			{"RootAgents", map[string]string{"AGENTS.md": "repository rules\n"}, codexFileWant("repository rules", "codex text")},
			{"ClaudeMdAlone", map[string]string{"CLAUDE.md": "claude rules\n"}, codexFileWant("", "codex text")},
			{"BothFiles", map[string]string{"AGENTS.md": "repository rules\n", "CLAUDE.md": "claude rules\n"}, codexFileWant("repository rules", "codex text")},
			{"NeitherFile", nil, codexFileWant("", "codex text")},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newRenderFixture(t, Store{Entries: []Entry{entryFor("c", "codex text", 1, "codex-file")}})
				for rel, content := range tt.files {
					f.writeAnchor(t, rel, content)
				}
				mustRender(t, f)
				if got := f.readAnchor(t, "AGENTS.override.md"); got != tt.want {
					t.Errorf("AGENTS.override.md = %q; want %q", got, tt.want)
				}
			})
		}
	})

	t.Run("BothFilesHoldTheShippedLayerWithNoEntry", func(t *testing.T) {
		t.Parallel()
		f := newRenderFixture(t, Store{})
		report := mustRender(t, f)
		if want := claudeFileWant(""); f.readAnchor(t, "CLAUDE.local.md") != want {
			t.Errorf("CLAUDE.local.md = %q; want %q", f.readAnchor(t, "CLAUDE.local.md"), want)
		}
		override := f.readAnchor(t, "AGENTS.override.md")
		if want := codexFileWant(""); override != want {
			t.Errorf("AGENTS.override.md = %q; want %q", override, want)
		}
		for _, heading := range []string{"## Batch your calls", "## Make every round of edits in this order"} {
			if !strings.Contains(override, heading) {
				t.Errorf("AGENTS.override.md lacks the shipped section %q", heading)
			}
		}
		if notebooks := "## Edit a Jupyter notebook"; strings.Contains(override, notebooks) {
			t.Errorf("AGENTS.override.md holds %q at an anchor that tracks no notebook", notebooks)
		}
		if want := []string{"CLAUDE.local.md", "AGENTS.override.md", ClaudeSettingsFile, BoardPolicySkillFile}; !slices.Equal(report.Written, want) {
			t.Errorf("report = %+v; want %v written", report, want)
		}
	})

	t.Run("RepositoryEntryUnderAShippedSlugRendersUnderTheRepositoryHeading", func(t *testing.T) {
		t.Parallel()
		f := newRenderFixture(t, Store{Entries: []Entry{entryFor(shippedStore.Ordered()[0].Slug, "mine", 1, "claude-file")}})
		mustRender(t, f)
		if want := claudeFileWant("", "mine"); f.readAnchor(t, "CLAUDE.local.md") != want {
			t.Errorf("CLAUDE.local.md = %q; want %q", f.readAnchor(t, "CLAUDE.local.md"), want)
		}
	})

	t.Run("OverrideReplacesTheShippedTextOnlyWhileTheSettingIsOn", func(t *testing.T) {
		t.Parallel()
		shipped := shippedStore.Ordered()[0]
		tests := []struct {
			name         string
			config       string
			wantOverride bool
		}{
			{"SettingOn", LymOverrideKey + ": true\n", true},
			{"SettingOff", LymOverrideKey + ": false\n", false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newRenderFixture(t, Store{})
				writeHeddleConfig(t, f.bolt, tt.config)
				var overrides Store
				if err := overrides.SetOverride(shipped.Slug, "tuned text"); err != nil {
					t.Fatal(err)
				}
				if err := SaveOverrides(f.bolt, overrides); err != nil {
					t.Fatal(err)
				}
				mustRender(t, f)
				want := claudeFileWant("")
				if tt.wantOverride {
					want = strings.Replace(want, shipped.Text, "tuned text", 1)
				}
				if got := f.readAnchor(t, "CLAUDE.local.md"); got != want {
					t.Errorf("CLAUDE.local.md = %q; want %q", got, want)
				}
			})
		}
	})

	t.Run("OverrideWithoutEffectLeavesTheShippedText", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			config string
			slug   string
		}{
			{"NoHeddleConfigDefaultsOff", "", shippedStore.Ordered()[0].Slug},
			{"StaleOverrideOfAnUnshippedSlug", LymOverrideKey + ": true\n", "no-longer-shipped"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newRenderFixture(t, Store{})
				if tt.config != "" {
					writeHeddleConfig(t, f.bolt, tt.config)
				}
				if err := SaveOverrides(f.bolt, Store{Entries: []Entry{{Slug: tt.slug, Text: "tuned text"}}}); err != nil {
					t.Fatal(err)
				}
				report := mustRender(t, f)
				if want := claudeFileWant(""); f.readAnchor(t, "CLAUDE.local.md") != want {
					t.Errorf("CLAUDE.local.md = %q; want %q", f.readAnchor(t, "CLAUDE.local.md"), want)
				}
				if len(report.Warnings) != 0 {
					t.Errorf("warnings = %v; want none", report.Warnings)
				}
			})
		}
	})

	t.Run("UnusableOverrideFileLeavesTheShippedTextStanding", func(t *testing.T) {
		t.Parallel()
		shipped := shippedStore.Ordered()[0]
		tests := []struct {
			name        string
			file        string
			wantWarning bool
		}{
			{"MalformedJSON", `{"entries": [`, true},
			{"BlankText", `{"entries": [{"slug": "` + shipped.Slug + `", "text": "  \n"}]}`, false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newRenderFixture(t, claudeStore)
				writeHeddleConfig(t, f.bolt, LymOverrideKey+": true\n")
				if err := os.WriteFile(filepath.Join(f.bolt, OverrideFileName), []byte(tt.file), 0o644); err != nil {
					t.Fatal(err)
				}
				report := mustRender(t, f)
				if want := claudeFileWant("", "one", "two"); f.readAnchor(t, "CLAUDE.local.md") != want {
					t.Errorf("CLAUDE.local.md = %q; want %q", f.readAnchor(t, "CLAUDE.local.md"), want)
				}
				if tt.wantWarning {
					if len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], OverrideFileName) {
						t.Errorf("warnings = %v; want one naming %s", report.Warnings, OverrideFileName)
					}
				} else if len(report.Warnings) != 0 {
					t.Errorf("warnings = %v; want none", report.Warnings)
				}
			})
		}
	})

	t.Run("UnmarkedFileIsLeftAlone", func(t *testing.T) {
		t.Parallel()
		f := newRenderFixture(t, claudeStore)
		f.writeAnchor(t, "CLAUDE.local.md", "mine\n")
		report := mustRender(t, f)
		if f.readAnchor(t, "CLAUDE.local.md") != "mine\n" {
			t.Error("unmarked CLAUDE.local.md was overwritten")
		}
		if len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], "CLAUDE.local.md") {
			t.Errorf("warnings = %v; want one naming CLAUDE.local.md", report.Warnings)
		}

		f = newRenderFixture(t, Store{Entries: []Entry{entryFor("c", "codex", 1, "codex-file")}})
		f.writeAnchor(t, "CLAUDE.local.md", "mine\n")
		mustRender(t, f)
		if f.readAnchor(t, "CLAUDE.local.md") != "mine\n" {
			t.Error("unmarked CLAUDE.local.md was removed")
		}
	})

	t.Run("OffExcludedTargetIsNotWritten", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			excluded []string
			want     string
		}{
			{"TargetOff", []string{".heddle"}, fabricengine.ExcludeWayForward("CLAUDE.local.md")},
			{"TempDirOff", []string{"CLAUDE.local.md"}, fabricengine.ExcludeWayForward(".heddle")},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newRenderFixture(t, claudeStore)
				f.excluded = tt.excluded
				report := mustRender(t, f)
				if f.anchorHas("CLAUDE.local.md") || f.anchorHas(".heddle") {
					t.Error("a file was written although the exclude list lacks a path")
				}
				if !slices.Contains(report.Warnings, tt.want) {
					t.Errorf("warnings = %v; want %q", report.Warnings, tt.want)
				}
			})
		}
	})

	t.Run("BlockedTempDirWritesNoFile", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			setup func(f renderFixture, t *testing.T)
		}{
			{"File", func(f renderFixture, t *testing.T) { f.writeAnchor(t, ".heddle", "x") }},
			{"DirWithOtherFile", func(f renderFixture, t *testing.T) { f.writeAnchor(t, ".heddle/notes.txt", "x") }},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newRenderFixture(t, claudeStore)
				tt.setup(f, t)
				report := mustRender(t, f)
				if f.anchorHas("CLAUDE.local.md") {
					t.Error("CLAUDE.local.md written although .heddle is blocked")
				}
				if len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], ".heddle") || !strings.Contains(report.Warnings[0], "lym heddle render") {
					t.Errorf("warnings = %v; want one naming .heddle and lym heddle render", report.Warnings)
				}
			})
		}
	})

	t.Run("LeftoverTempFileIsOverwritten", func(t *testing.T) {
		t.Parallel()
		f := newRenderFixture(t, claudeStore)
		f.writeAnchor(t, ".heddle/claude-file.tmp", "half a render")
		mustRender(t, f)
		if !strings.HasPrefix(f.readAnchor(t, "CLAUDE.local.md"), Marker) || f.anchorHas(".heddle") {
			t.Error("leftover temp file not overwritten, or .heddle left behind")
		}
	})

	t.Run("OnlyLimitsTheTargets", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name          string
			only          []string
			wantClaude    bool
			wantOverrides bool
		}{
			{"CodexFileAlone", []string{"codex-file"}, false, true},
			{"ClaudeFileAlone", []string{"claude-file"}, true, false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newRenderFixture(t, Store{Entries: []Entry{entryFor("mine", "t", 1, "agents-file")}})
				mustRender(t, f, tt.only...)
				if f.anchorHas("CLAUDE.local.md") != tt.wantClaude || f.anchorHas("AGENTS.override.md") != tt.wantOverrides {
					t.Errorf("Only %v: CLAUDE.local.md present = %v, AGENTS.override.md present = %v; want %v and %v",
						tt.only, f.anchorHas("CLAUDE.local.md"), f.anchorHas("AGENTS.override.md"), tt.wantClaude, tt.wantOverrides)
				}
			})
		}
	})

	t.Run("HeldBoltLockFailsOnlyARenderWhoseStoreDoesNotRead", func(t *testing.T) {
		t.Parallel()
		f := newRenderFixture(t, claudeStore)
		boltLockPath, err := fabricengine.BoltLockPath(f.bolt, fabriclayout.BoardWriteLockFile)
		if err != nil {
			t.Fatal(err)
		}
		held, err := lock.AcquireWriteLock(boltLockPath)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = held.Release() }()
		r := Renderer{BoltLockWait: observeWindow}

		if _, err := r.Render(f.request()); err != nil {
			t.Fatalf("Render() over a whole store = %v; want it read without the Bolt lock", err)
		}
		if want := claudeFileWant("", "one", "two"); f.readAnchor(t, "CLAUDE.local.md") != want {
			t.Errorf("CLAUDE.local.md = %q; want %q", f.readAnchor(t, "CLAUDE.local.md"), want)
		}
		entries, err := r.FileEntries(f.bolt, f.anchor, "claude")
		if err != nil {
			t.Fatalf("FileEntries() over a whole store = %v; want it read without the Bolt lock", err)
		}
		if texts := passageTexts(entries); len(texts) < 2 || !slices.Equal(texts[len(texts)-2:], []string{"one", "two"}) {
			t.Errorf("FileEntries() = %v; want the store's entries one and two last", texts)
		}

		shipped := shippedStore.Ordered()[0]
		writeHeddleConfig(t, f.bolt, LymOverrideKey+": true\n")
		var overrides Store
		if err := overrides.SetOverride(shipped.Slug, "tuned text"); err != nil {
			t.Fatal(err)
		}
		if err := SaveOverrides(f.bolt, overrides); err != nil {
			t.Fatal(err)
		}
		// A wait the test would time out on shows that a whole store and override file never take the lock.
		done := renderInBackground(Renderer{BoltLockWait: time.Hour}, f.request())
		requireFinished(t, done)
		if want := strings.Replace(claudeFileWant("", "one", "two"), shipped.Text, "tuned text", 1); f.readAnchor(t, "CLAUDE.local.md") != want {
			t.Errorf("CLAUDE.local.md = %q; want %q", f.readAnchor(t, "CLAUDE.local.md"), want)
		}
		writeHeddleConfig(t, f.bolt, LymOverrideKey+": false\n")

		if err := os.WriteFile(filepath.Join(f.bolt, FileName), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Render(f.request()); err != nil {
			t.Fatalf("Render() over a blank store = %v; want it read after the lock wait", err)
		}
		if want := claudeFileWant(""); f.readAnchor(t, "CLAUDE.local.md") != want {
			t.Errorf("CLAUDE.local.md = %q; want %q", f.readAnchor(t, "CLAUDE.local.md"), want)
		}

		if err := os.WriteFile(filepath.Join(f.bolt, FileName), []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(f.anchor, "CLAUDE.local.md")); err != nil {
			t.Fatal(err)
		}
		_, err = r.Render(f.request())
		if err == nil || !strings.Contains(err.Error(), "lym heddle render") || !strings.Contains(err.Error(), "does not decode") {
			t.Errorf("Render() over an undecodable store = %v; want an error naming the decode failure and lym heddle render", err)
		}
		if f.anchorHas("CLAUDE.local.md") || f.anchorHas(".heddle") {
			t.Error("a failed render wrote something")
		}
	})

	t.Run("ReadWaitsForTheBoltLock", func(t *testing.T) {
		t.Parallel()
		f := newRenderFixture(t, Store{})
		if err := os.Remove(filepath.Join(f.bolt, FileName)); err != nil {
			t.Fatal(err)
		}
		boltLockPath, err := fabricengine.BoltLockPath(f.bolt, fabriclayout.BoardWriteLockFile)
		if err != nil {
			t.Fatal(err)
		}
		held, err := lock.AcquireWriteLock(boltLockPath)
		if err != nil {
			t.Fatal(err)
		}
		done := renderInBackground(Renderer{BoltLockWait: 30 * time.Second}, f.request())
		requireStillBlocked(t, done)
		if f.anchorHas("CLAUDE.local.md") {
			t.Error("a file was written while the Bolt lock was held")
		}
		saveStore(t, f.bolt, claudeStore)
		if err := held.Release(); err != nil {
			t.Fatal(err)
		}
		requireFinished(t, done)
		if want := claudeFileWant("", "one", "two"); f.readAnchor(t, "CLAUDE.local.md") != want {
			t.Errorf("CLAUDE.local.md = %q; want the new store's text", f.readAnchor(t, "CLAUDE.local.md"))
		}

		// An override file that is absent while the setting is on makes a whole store wait too.
		writeHeddleConfig(t, f.bolt, LymOverrideKey+": true\n")
		held, err = lock.AcquireWriteLock(boltLockPath)
		if err != nil {
			t.Fatal(err)
		}
		done = renderInBackground(Renderer{BoltLockWait: 30 * time.Second}, f.request())
		requireStillBlocked(t, done)
		shipped := shippedStore.Ordered()[0]
		var overrides Store
		if err := overrides.SetOverride(shipped.Slug, "tuned text"); err != nil {
			t.Fatal(err)
		}
		if err := SaveOverrides(f.bolt, overrides); err != nil {
			t.Fatal(err)
		}
		if err := held.Release(); err != nil {
			t.Fatal(err)
		}
		requireFinished(t, done)
		if want := strings.Replace(claudeFileWant("", "one", "two"), shipped.Text, "tuned text", 1); f.readAnchor(t, "CLAUDE.local.md") != want {
			t.Errorf("CLAUDE.local.md = %q; want %q", f.readAnchor(t, "CLAUDE.local.md"), want)
		}
	})

	t.Run("RenderLockSerializesRenders", func(t *testing.T) {
		t.Parallel()
		f := newRenderFixture(t, claudeStore)
		lockDir := filepath.Join(f.scratch, lymdirs.HeddleDirName)
		if err := os.MkdirAll(lockDir, 0o755); err != nil {
			t.Fatal(err)
		}
		held, err := lock.AcquireWriteLock(filepath.Join(lockDir, "render.lock"))
		if err != nil {
			t.Fatal(err)
		}
		done := renderInBackground(Renderer{}, f.request())
		requireStillBlocked(t, done)
		if f.anchorHas("CLAUDE.local.md") || f.anchorHas(".heddle") {
			t.Error("a render wrote while another held the render lock")
		}
		if err := held.Release(); err != nil {
			t.Fatal(err)
		}
		requireFinished(t, done)
		if !f.anchorHas("CLAUDE.local.md") {
			t.Error("the render did not complete after the render lock was released")
		}
	})

	t.Run("ShowAndPassagesWriteNothing", func(t *testing.T) {
		t.Parallel()
		f := newRenderFixture(t, Store{Entries: []Entry{
			entryFor("b", "prompt two", 2, "claude-prompt"),
			entryFor("a", "prompt one", 1, "claude-prompt"),
			entryFor("c", "file text", 3, "claude-file"),
			entryFor("d", "shared text", 4, "agents-prompt"),
			entryFor("e", "shared and orch text", 5, "agents-prompt", "orch-prompt"),
		}})
		r := Renderer{}
		shown, err := r.Show(f.bolt, "claude-file", f.anchor)
		if err != nil || shown != claudeFileWant("", "file text") {
			t.Errorf("Show(claude-file) = %q, %v", shown, err)
		}
		shown, err = r.Show(f.bolt, "claude-prompt", f.anchor)
		if err != nil || shown != "prompt one\n\nprompt two\n\nshared text\n\nshared and orch text" {
			t.Errorf("Show(claude-prompt) = %q, %v", shown, err)
		}
		if _, err := r.Show(f.bolt, "nope", f.anchor); err == nil || !strings.Contains(err.Error(), "claude-file") {
			t.Errorf("Show(nope) = %v; want an error naming the valid targets", err)
		}
		if _, err := r.Show(f.bolt, "agents-file", f.anchor); err == nil || !strings.Contains(err.Error(), "claude-file, codex-file") || !strings.Contains(err.Error(), "lym heddle show <target>") {
			t.Errorf("Show(agents-file) = %v; want a refusal naming the targets it renders into and lym heddle show", err)
		}
		if _, err := r.Show(f.bolt, "agents-prompt", f.anchor); err == nil || !strings.Contains(err.Error(), "claude-prompt, codex-prompt") || !strings.Contains(err.Error(), "lym heddle show <target>") {
			t.Errorf("Show(agents-prompt) = %v; want a refusal naming the targets it renders into and lym heddle show", err)
		}
		claude, err := r.Passages(f.bolt, f.anchor, "claude", "")
		if err != nil || !slices.Equal(passageTexts(claude), []string{"prompt one", "prompt two", "shared text", "shared and orch text"}) {
			t.Errorf("Passages(claude) = %v, %v", claude, err)
		}
		claudeOrch, err := r.Passages(f.bolt, f.anchor, "claude", "orch")
		glossary := strings.TrimRight(glossaryCoreText, "\n")
		orchRules := shippedOrchRulesText(t)
		if err != nil || !slices.Equal(passageTexts(claudeOrch), []string{orchRules, glossary, "prompt one", "prompt two", "shared text", "shared and orch text"}) {
			t.Errorf("Passages(claude, orch) = %v, %v; want each text once", claudeOrch, err)
		}
		codex, err := r.Passages(f.bolt, f.anchor, "codex", "")
		if err != nil || !slices.Equal(passageTexts(codex), []string{"shared text", "shared and orch text"}) {
			t.Errorf("Passages(codex) = %v, %v; want the two agents-prompt texts", codex, err)
		}
		if f.anchorHas("CLAUDE.local.md") || f.anchorHas(".heddle") {
			t.Error("Show or Passages wrote a file")
		}
	})

	t.Run("OrchPromptReachesOnlyOrchSessions", func(t *testing.T) {
		t.Parallel()
		f := newRenderFixture(t, Store{Entries: []Entry{
			entryFor("rules", "orch rule", 2, "orch-prompt"),
			entryFor("both", "shared rule", 3, "claude-prompt", "orch-prompt"),
			entryFor("house", "house rule", 1, "claude-prompt"),
		}})
		r := Renderer{}
		glossary := strings.TrimRight(glossaryCoreText, "\n")
		orchRules := shippedOrchRulesText(t)
		tests := []struct {
			name   string
			engine string
			role   string
			want   []string
		}{
			{"ClaudeOrch", "claude", "orch", []string{orchRules, glossary, "house rule", "orch rule", "shared rule"}},
			{"ClaudeNumberedOrch", "claude", "orch-2", []string{orchRules, glossary, "house rule", "orch rule", "shared rule"}},
			{"CodexOrch", "codex", "orch", []string{orchRules, glossary, "orch rule", "shared rule"}},
			{"ClaudeWriter", "claude", "writer", []string{"house rule", "shared rule"}},
			{"ClaudeOrchLookalike", "claude", "orchard", []string{"house rule", "shared rule"}},
			{"CodexWriter", "codex", "writer", nil},
		}
		for _, tt := range tests {
			got, err := r.Passages(f.bolt, f.anchor, tt.engine, tt.role)
			if err != nil || !slices.Equal(passageTexts(got), tt.want) {
				t.Errorf("%s: Passages(%q, %q) = %v, %v; want %v", tt.name, tt.engine, tt.role, got, err, tt.want)
			}
		}
		shown, err := r.Show(f.bolt, "orch-prompt", f.anchor)
		if err != nil || shown != orchRules+"\n\n"+glossary+"\n\norch rule\n\nshared rule" {
			t.Errorf("Show(orch-prompt) = %q, %v; want the shipped orch rules, the core glossary, then the two orch passages", shown, err)
		}
	})
}
