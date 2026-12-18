// jobtexts_test.go pins PATTERN-one-job-text over every text lym ships to agents:
// the registered stencils, the orch role and its files, the deployed specs, the board policy and the shipped skills.
// One scan fails on a line that stands word for word in two texts, past the count repeatedLineList records for them.
// The list may only shrink.
// The other scan fails on a job's telling phrase in a text other than the one that owns the job.
// A rule retold in new words passes both scans; review holds that.

package stencils

import (
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/contracts/specs"
	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The module-relative places of the shipped texts that no registry this package reads embeds.
const (
	// boardPolicyFile is the board policy, the opening of the board-policy skill.
	boardPolicyFile = "internal/heddleengine/board-policy.md"
	// skillsDir holds the shipped skills.
	skillsDir = "plugins/ly/skills"
)

// codexEngine is the engine whose engine blocks the repeated-line scan leaves out:
// each says what another engine's copy says in Codex's terms, so its repeats are meant to exist.
const codexEngine = "codex"

// repeatedLineMinWords is the fewest words a line holds for the repeated-line scan to count it.
// It spares the short sentences two texts may share by chance.
const repeatedLineMinWords = 12

// repeatedSetSeparator joins the text names of a repeated-line set's key.
const repeatedSetSeparator = " + "

// listMarkerPattern matches the markdown list marker that opens a trimmed line.
var listMarkerPattern = regexp.MustCompile(`^(?:[-*+]|\d+\.)\s+`)

// jobPhraseRow names one job whose rules one shipped text owns, and the phrases only that rule uses.
type jobPhraseRow struct {
	// job names the job in a failure.
	job string
	// owner names the owning text in a failure.
	owner string
	// owns reports whether the text keyed name owns the job.
	owns func(name string) bool
	// phrases are each written in lower case and matched against the lower-cased sentence.
	phrases []string
}

// jobPhraseRows is the phrase table: a row's phrase in a text its owns function rejects fails the scan.
// The change that merges a job's copies into one text adds the job's row.
var jobPhraseRows = []jobPhraseRow{
	{
		job:   "the edit rule",
		owner: "each engine's edit-directive copy",
		owns: func(name string) bool {
			return name == stencilstore.EngineBlockName(path.Base(path.Dir(name)), editdirective.EngineBlock)
		},
		phrases: editRulePhrases,
	},
	{
		job:     "what a run is refused",
		owner:   "loom-fragment-run-limits",
		owns:    ownedBy("loom-fragment-run-limits"),
		phrases: []string{"lists as hub-wide", "refuses a run's agent that creates or promotes", "holds the tmux tests"},
	},
	{
		job:     "the change description's content",
		owner:   "loom-final-summary-spec",
		owns:    ownedBy("loom-final-summary-spec"),
		phrases: []string{"item 3 of the task", "at most 72 characters"},
	},
	{
		job:     "what every plan card keeps",
		owner:   "loom-fragment-card-claims",
		owns:    ownedBy("loom-fragment-card-claims"),
		phrases: []string{"who reads or writes a field or value"},
	},
	{
		job:     "the rename mechanic",
		owner:   "loom-fragment-rename-mechanic",
		owns:    ownedBy("loom-fragment-rename-mechanic"),
		phrases: []string{"zero remaining old-name"},
	},
	{
		job:     "what a design agent may write",
		owner:   "loom-fragment-design-write-limits",
		owns:    ownedBy("loom-fragment-design-write-limits"),
		phrases: []string{"counts as editing it"},
	},
	{
		job:     "a raddle proposal's field forms",
		owner:   "raddle-proposal-spec",
		owns:    ownedBy("raddle-proposal-spec"),
		phrases: []string{"not four darns", "crosses the <name> boundary"},
	},
	{
		job:     "the timed gate call host rule",
		owner:   specs.GateTimedHostSpecName,
		owns:    ownedBy(specs.GateTimedHostSpecName),
		phrases: []string{"times from different hosts do not compare", "names local times"},
	},
}

// ownedBy returns an owns function that accepts the one text keyed owner.
func ownedBy(owner string) func(name string) bool {
	return func(name string) bool { return name == owner }
}

// jobTexts returns the agent-facing body of every text lym ships to agents.
// A stencil or a spec is keyed by its registered name, and a file read from the module by its module-relative path.
func jobTexts(t *testing.T) map[string]string {
	t.Helper()

	texts := registeredBodies(t)
	add := func(name, body string) {
		if _, taken := texts[name]; taken {
			t.Fatalf("two shipped texts are keyed %q; want one", name)
		}
		texts[name] = stencil.StripLeadingComment(body)
	}

	reg := specs.Registry()
	for _, name := range reg.Names() {
		def, ok := reg.Default(name)
		if !ok {
			t.Fatalf("specs.Registry().Default(%q) = _, false; want true for a name Names() returned", name)
		}
		add(name, string(def))
	}

	policy, err := os.ReadFile(filepath.Join(scankit.Root(t), boardPolicyFile))
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = _, %v; want nil error", boardPolicyFile, err)
	}
	add(boardPolicyFile, string(policy))

	scanned := scankit.Walk(t, scankit.Options{Roots: []string{skillsDir}, Filter: scankit.All, Exts: []string{".md"}},
		func(f *scankit.File) { add(f.Rel, string(f.Data)) })
	scankit.RequireFloor(t, scanned, 1, "shipped skill files")
	return texts
}

// normalizedRepeatLine returns line with its surrounding space and list marker cut.
// Its words come back single-spaced and lower-cased.
// It reports whether the line holds repeatedLineMinWords words or more.
func normalizedRepeatLine(line string) (string, bool) {
	words := strings.Fields(listMarkerPattern.ReplaceAllString(strings.TrimSpace(line), ""))
	if len(words) < repeatedLineMinWords {
		return "", false
	}
	return strings.ToLower(strings.Join(words, " ")), true
}

// repeatedLineSets maps each set of two or more texts that share a counted line to how many such lines they share.
// A line shared by three texts counts once, for the set of all three.
// A set's key is its text names, sorted and joined by repeatedSetSeparator.
func repeatedLineSets(texts map[string]string) map[string]int {
	holders := make(map[string]map[string]bool)
	for name, body := range texts {
		for _, line := range strings.Split(body, "\n") {
			normalized, counted := normalizedRepeatLine(line)
			if !counted {
				continue
			}
			if holders[normalized] == nil {
				holders[normalized] = make(map[string]bool)
			}
			holders[normalized][name] = true
		}
	}
	sets := make(map[string]int)
	for _, names := range holders {
		if len(names) > 1 {
			sets[strings.Join(slices.Sorted(maps.Keys(names)), repeatedSetSeparator)]++
		}
	}
	return sets
}

// repeatedLineFailures returns one sorted failure per set whose count differs from its entry in list.
// A set list lacks fails, and so does an entry whose set shares no line any more.
func repeatedLineFailures(sets, list map[string]int) []string {
	var failures []string
	for key, count := range sets {
		listed, ok := list[key]
		switch {
		case !ok:
			failures = append(failures, fmt.Sprintf(
				"%s: %d shared lines of %d words or more; state each in one text that the others include or name",
				key, count, repeatedLineMinWords))
		case count > listed:
			failures = append(failures, fmt.Sprintf(
				"%s: %d shared lines, past the list's %d; state each new one in one text that the others include or name",
				key, count, listed))
		case count < listed:
			failures = append(failures, fmt.Sprintf("%s: %d shared lines, under the list's %d; lower the entry to %d",
				key, count, listed, count))
		}
	}
	for key := range list {
		if _, ok := sets[key]; !ok {
			failures = append(failures, key+": no shared line; remove its entry")
		}
	}
	slices.Sort(failures)
	return failures
}

// jobPhraseSentences returns each sentence of body whose lower-cased text holds one of phrases.
// Each phrase is written in lower case.
func jobPhraseSentences(body string, phrases []string) []string {
	var found []string
	for _, sentence := range sentenceSplitPattern.Split(body, -1) {
		if containsAny(strings.ToLower(sentence), phrases) {
			found = append(found, strings.TrimSpace(sentence))
		}
	}
	return found
}

// TestJobTexts_NoNewRepeatedLine fails when a set of shipped texts shares more lines than repeatedLineList records.
// It also fails when a set shares fewer, or none, so the list only shrinks.
// A narrowed gate runs it only when a shipped text or a package it reads changes; a whole gate always runs it.
//
//testtiming:keep pins PATTERN-one-job-text's repeated-line list over every shipped text, a guard that fires which no other test asserts
//lym:guard
//lym:watch contracts/stencils/*.go contracts/stencils/*.md contracts/stencils/*/*.md contracts/stencils/*/*/*.md
//lym:watch contracts/stencils/*/*/*/*.md contracts/orchrole/* contracts/specs/* internal/stencil/*.go
//lym:watch internal/stencilstore/*.go internal/heddleengine/board-policy.md plugins/ly/skills/*.md
//lym:watch plugins/ly/skills/*/*.md
func TestJobTexts_NoNewRepeatedLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	texts := jobTexts(t)
	codexBlocks := stencilstore.EngineBlockName(codexEngine, "") + "/"
	for name := range texts {
		if strings.HasPrefix(name, codexBlocks) {
			delete(texts, name)
		}
	}
	for _, failure := range repeatedLineFailures(repeatedLineSets(texts), repeatedLineList) {
		t.Error(failure)
	}
}

// TestJobTexts_JobPhraseOnlyInItsOwner fails when a shipped text holds a phrase of jobPhraseRows outside the row's owner.
// A narrowed gate runs it only when a shipped text or a package it reads changes; a whole gate always runs it.
//
//testtiming:keep pins PATTERN-one-job-text's phrase table, the edit rule among its rows, a guard that fires which no other test asserts
//lym:guard
//lym:watch contracts/stencils/*.go contracts/stencils/*.md contracts/stencils/*/*.md contracts/stencils/*/*/*.md
//lym:watch contracts/stencils/*/*/*/*.md contracts/orchrole/* contracts/specs/* internal/stencil/*.go
//lym:watch internal/stencilstore/*.go internal/heddleengine/board-policy.md plugins/ly/skills/*.md
//lym:watch plugins/ly/skills/*/*.md internal/editdirective/*.go
func TestJobTexts_JobPhraseOnlyInItsOwner(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	texts := jobTexts(t)
	for _, row := range jobPhraseRows {
		for name, body := range texts {
			if row.owns(name) {
				continue
			}
			for _, sentence := range jobPhraseSentences(body, row.phrases) {
				t.Errorf("%s: %q states %s, which %s owns; include or name the owner instead", name, sentence, row.job, row.owner)
			}
		}
	}
}

// TestJobTextScans_SyntheticRows proves each scan fires on texts that break its rule and passes texts that keep it.
// The scans over the shipped texts cannot show that while those texts comply.
//
//testtiming:keep proves each job-text scan fires on a text that breaks its rule, which the scans over the shipped texts cannot show while they comply
func TestJobTextScans_SyntheticRows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("RepeatedLineSets", func(t *testing.T) {
		t.Parallel()

		twelve := "one two three four five six seven eight nine ten eleven twelve"
		texts := map[string]string{
			"a": "- " + twelve + "\nshort line",
			"b": "1.  One two three four five six seven eight nine ten eleven TWELVE\n" + twelve + " thirteen",
			"c": "one two three four five six seven eight nine ten eleven",
			"d": twelve + " thirteen",
		}
		want := map[string]int{"a + b": 1, "b + d": 1}
		got := repeatedLineSets(texts)
		if !maps.Equal(got, want) {
			t.Errorf("repeatedLineSets() = %v; want %v", got, want)
		}
	})

	tests := []struct {
		name string
		sets map[string]int
		list map[string]int
		want []string
	}{
		{"Listed", map[string]int{"a + b": 2}, map[string]int{"a + b": 2}, nil},
		{"Unlisted", map[string]int{"a + b": 1}, map[string]int{}, []string{
			"a + b: 1 shared lines of 12 words or more; state each in one text that the others include or name",
		}},
		{"PastTheList", map[string]int{"a + b": 3}, map[string]int{"a + b": 2}, []string{
			"a + b: 3 shared lines, past the list's 2; state each new one in one text that the others include or name",
		}},
		{"UnderTheList", map[string]int{"a + b": 1}, map[string]int{"a + b": 2}, []string{
			"a + b: 1 shared lines, under the list's 2; lower the entry to 1",
		}},
		{"Gone", map[string]int{}, map[string]int{"a + b": 2}, []string{"a + b: no shared line; remove its entry"}},
	}
	for _, tt := range tests {
		t.Run("RepeatedLineFailures_"+tt.name, func(t *testing.T) {
			t.Parallel()
			if got := repeatedLineFailures(tt.sets, tt.list); !slices.Equal(got, tt.want) {
				t.Errorf("repeatedLineFailures(%v, %v) = %q; want %q", tt.sets, tt.list, got, tt.want)
			}
		})
	}

	phrases := []struct {
		name string
		body string
		want []string
	}{
		{"Heredoc", "Fix it. If the change is large, rewrite it with a heredoc.", []string{"If the change is large, rewrite it with a heredoc."}},
		{"NeverByShell", "Change the file never by shell.", []string{"Change the file never by shell."}},
		{"ReadOnlyShell", "Read the range with `sed -n`.", nil},
		{"NoPhrase", "Read the plan. Write the report.", nil},
	}
	for _, tt := range phrases {
		t.Run("JobPhraseSentences_"+tt.name, func(t *testing.T) {
			t.Parallel()
			if got := jobPhraseSentences(tt.body, editRulePhrases); !slices.Equal(got, tt.want) {
				t.Errorf("jobPhraseSentences(%q) = %q; want %q", tt.body, got, tt.want)
			}
		})
	}
}
