// jobtexts_test.go pins that one shipped text holds each job's rules, over all agent texts:
// stencils, orch role, specs, board policy and skills.
// It fails on lines texts share word for word past a list that may only shrink, and on a job's phrase outside its owner.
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

// The engine blocks the phrase table names as owners of a job.
const (
	// awaitReadyBlock waits on a command until it answers ready.
	awaitReadyBlock = "await-ready"
	// forkWaitBlock waits on a session's forks.
	forkWaitBlock = "fork-wait"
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
		job:     "the edit rule",
		owner:   "each engine's edit-directive copy",
		owns:    isEditDirectiveCopy,
		phrases: editRulePhrases,
	},
	{
		job:     "the ban on detached processes",
		owner:   "each engine's edit-directive copy",
		owns:    isEditDirectiveCopy,
		phrases: []string{"background or detached process"},
	},
	{
		job:     "where a build may not run",
		owner:   "heddle's shipped lym-build-places entry, which every agent's instruction file carries and no scan reads",
		owns:    func(string) bool { return false },
		phrases: []string{"restore or compile anything under"},
	},
	{
		job:     "keeping private repositories out of public text",
		owner:   "heddle's shipped lym-private-names entry, which every agent's instruction file carries and no scan reads",
		owns:    func(string) bool { return false },
		phrases: []string{"name no private repository"},
	},
	{
		job:     "what an audit writes and leaves alone",
		owner:   "audit-fragment-outcome",
		owns:    ownedBy("audit-fragment-outcome"),
		phrases: []string{"picks which proposals become board notes"},
	},
	{
		job:     "how an audit reads transcripts",
		owner:   "audit-fragment-reading",
		owns:    ownedBy("audit-fragment-reading"),
		phrases: []string{"a moment is one span of at most"},
	},
	{
		job:     "where an audit's proposals go",
		owner:   "audit-fragment-routing",
		owns:    ownedBy("audit-fragment-routing"),
		phrases: []string{"a mechanical fault becomes a check"},
	},
	{
		job:     "the darn writer's measurement calls",
		owner:   "darn-fragment-measurements",
		owns:    ownedBy("darn-fragment-measurements"),
		phrases: []string{"plan no after figures"},
	},
	{
		job:     "what a code fixer of a failed gate does",
		owner:   "gatefix-fragment-fix-rules",
		owns:    ownedBy("gatefix-fragment-fix-rules"),
		phrases: []string{"never delete, skip or weaken"},
	},
	{
		job:     "the failures a gate fixer leaves",
		owner:   "gatefix-fragment-what-to-leave",
		owns:    ownedBy("gatefix-fragment-what-to-leave"),
		phrases: []string{"intended assertion, or that needs a choice"},
	},
	{
		job:     "a gate fixer's commits",
		owner:   "gatefix-fragment-commit-subject",
		owns:    ownedBy("gatefix-fragment-commit-subject"),
		phrases: []string{"says what the fix repairs"},
	},
	{
		job:     "implementing a plan's card",
		owner:   "implementer-fragment-card",
		owns:    ownedBy("implementer-fragment-card"),
		phrases: []string{"pins the exact subject", "retires the old name"},
	},
	{
		job:     "an implementer's report fields",
		owner:   "implementer-fragment-report-fields",
		owns:    ownedBy("implementer-fragment-report-fields"),
		phrases: []string{"unable to reach a value it uses"},
	},
	{
		job:     "saving lens reports before judging them",
		owner:   "fan-fragment-run",
		owns:    ownedBy("fan-fragment-run"),
		phrases: []string{"that returned no report gets its file too"},
	},
	{
		job:     "the dispositions of a review finding",
		owner:   "fan-fragment-dispositions",
		owns:    ownedBy("fan-fragment-dispositions"),
		phrases: []string{"one sound change means the finding is fixed"},
	},
	{
		job:     "how a twill writer goes on after fork0",
		owner:   "twill-fragment-writer-fork-resume",
		owns:    ownedBy("twill-fragment-writer-fork-resume"),
		phrases: []string{"finds its partial files archived"},
	},
	{
		job:   "waiting for another session's answer",
		owner: "each engine's await-ready copy, and the Claude fork-wait block, which gives up after five answers",
		owns: func(name string) bool {
			return name == stencilstore.EngineBlockName(path.Base(path.Dir(name)), awaitReadyBlock) ||
				name == stencilstore.EngineBlockName("claude", forkWaitBlock)
		},
		phrases: []string{"while it answers `ready: false`"},
	},
	{
		job:     "learning how an external tool behaves",
		owner:   "loom-fragment-external-tools",
		owns:    ownedBy("loom-fragment-external-tools"),
		phrases: []string{"shows the test ran, not skipped"},
	},
	{
		job:     "what an agent does when its gate call did not run the tests",
		owner:   "loom-fragment-tests-not-run",
		owns:    ownedBy("loom-fragment-tests-not-run"),
		phrases: []string{"quote the call's answer word for word"},
	},
	{
		job:     "reading text from outside the hub",
		owner:   "loom-fragment-outside-text",
		owns:    ownedBy("loom-fragment-outside-text"),
		phrases: []string{"text a stranger may have written", "stands in outside text"},
	},
	{
		job:     "what a run is refused",
		owner:   "loom-fragment-run-limits",
		owns:    ownedBy("loom-fragment-run-limits"),
		phrases: []string{"lists as hub-wide", "refuses a run's agent that creates, promotes", "holds the tmux tests"},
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
		job:     "when a task or a part takes each run profile",
		owner:   specs.BoardEntryTypesSpecName,
		owns:    ownedBy(specs.BoardEntryTypesSpecName),
		phrases: []string{"already reviewed the design", "trust or process boundary", "nothing left to find out"},
	},
	{
		job:     "the causes of a review escalation",
		owner:   specs.LoomRunCallsSpecName,
		owns:    ownedBy(specs.LoomRunCallsSpecName),
		phrases: []string{"stayed unchanged for the configured", "found no progress on recurring gating findings"},
	},
	{
		job:     "who settles a call on a run, and what counts as an operator decision",
		owner:   specs.LoomRunCallsSpecName,
		owns:    ownedBy(specs.LoomRunCallsSpecName),
		phrases: []string{"a run-level call decides how a run goes on", "is an unverified label"},
	},
	{
		job:     "recording a call on a run, and a closed scope",
		owner:   specs.LoomRunCallsSpecName,
		owns:    ownedBy(specs.LoomRunCallsSpecName),
		phrases: []string{"refuse every caller", "to added entries alone"},
	},
	{
		job:     "what the run's parent does at a review escalation",
		owner:   specs.LoomRunCallsSpecName,
		owns:    ownedBy(specs.LoomRunCallsSpecName),
		phrases: []string{"settle the round in this order"},
	},
	{
		job:     "the arbiter's rule at each cause of a review escalation",
		owner:   specs.LoomRunCallsSpecName,
		owns:    ownedBy(specs.LoomRunCallsSpecName),
		phrases: []string{"the parent's section above does not bind it"},
	},
	{
		job:     "answering a request to review a run's step",
		owner:   "orch-role-review-request",
		owns:    ownedBy("orch-role-review-request"),
		phrases: []string{"for a call it wants made rather than fixed"},
	},
	{
		job:     "where the orch files a bug in lym",
		owner:   "orch-role-findings",
		owns:    ownedBy("orch-role-findings"),
		phrases: []string{"lym's own bugs included when this hub works on loomyard"},
	},
	{
		job:     "what counts as the operator's go-ahead on the board",
		owner:   specs.BoardPolicyOperatorWordSpecName,
		owns:    ownedBy(specs.BoardPolicyOperatorWordSpecName),
		phrases: []string{"is never inferred from a question"},
	},
	{
		job:     "how a study's run fills its follow-up note",
		owner:   specs.BoardPolicyNotesSpecName,
		owns:    ownedBy(specs.BoardPolicyNotesSpecName),
		phrases: []string{"keeps what is still open in it", "mark the note holds for a decision still open"},
	},
	{
		job:     "the comment count of a vetted intake issue",
		owner:   specs.BoardIntakeSpecName,
		owns:    ownedBy(specs.BoardIntakeSpecName),
		phrases: []string{"pointer comments included"},
	},
	{
		job:     "the timed gate call host rule",
		owner:   specs.GateTimedHostSpecName,
		owns:    ownedBy(specs.GateTimedHostSpecName),
		phrases: []string{"times from different hosts do not compare", "names local times"},
	},
	{
		job:     "what a report to LoomYard may hold",
		owner:   specs.SelfreportContentSpecName,
		owns:    ownedBy(specs.SelfreportContentSpecName),
		phrases: []string{"may quote lym's own output", "credentials or environment values"},
	},
}

// isEditDirectiveCopy reports whether the text keyed name is some engine's copy of the edit directive.
func isEditDirectiveCopy(name string) bool {
	return name == stencilstore.EngineBlockName(path.Base(path.Dir(name)), editdirective.EngineBlock)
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

//testtiming:keep pins the repeated-line list over every shipped text, a guard that fires which no other test asserts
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

//testtiming:keep pins the table of each job's phrases, the edit rule among its rows, a guard that fires which no other test asserts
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
