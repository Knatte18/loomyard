// redfirstlanguage.go splits a red-first call by the languages of the hub and joins what each one's run ends with.
// The verb prints one verdict over all of them.

package gatecli

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/output"
)

// redFirstReport is what a red-first run ends with, before anything is printed.
type redFirstReport struct {
	// exit is the verb's exit code.
	exit int
	// base is the commit the tests ran on; set for a report with a verdict or with no test.
	base string
	// labels name the changed tests that ran, and red those of them that failed on the base.
	// red leaves out the failures that show nothing about the bug.
	labels, red []string
	// passed names the changed tests that ran in a judged tier run and failed in none; set by a checkout run.
	passed []string
	// redIn and ranIn give, per changed test, the numbers of the tiers whose run found it failing and of those that ran it.
	// A checkout run that runs each tier apart sets them.
	redIn, ranIn map[string][]int
	// exitRed names the changed tests that a tier's run found failing by its exit code alone; set by a checkout run.
	exitRed []string
	// skippedBesideExit names the changed tests that such a run held without running them.
	skippedBesideExit []string
	// extra holds more keys for the envelope of a red run.
	extra map[string]any
	// reason says why the run was refused, cancelled or cannot judge the tests.
	// For a red run it says why some failures on the base show nothing, and is empty when all of them count.
	reason string
}

// redFirstRefusal returns the report of a refused run, whose reason is formatted from format and args.
func redFirstRefusal(format string, args ...any) redFirstReport {
	return redFirstReport{exit: 1, reason: fmt.Sprintf(format, args...)}
}

// redFirstCancelled returns the report of a run that a terminating signal ended, with exit as its exit code.
func redFirstCancelled(exit int) redFirstReport {
	return redFirstReport{exit: exit, reason: "the call was cancelled; way forward: re-run the same command"}
}

// redFirstNoTest returns the report of a diff from base that adds or changes no test.
func redFirstNoTest(base string) redFirstReport {
	return redFirstReport{exit: gateslot.RedFirstNoTestExit, base: base}
}

// redFirstCannotJudge returns the report of a run that cannot judge the tests on the base, for reason.
func redFirstCannotJudge(reason string) redFirstReport {
	return redFirstReport{exit: gateslot.RedFirstUnjudgedExit, reason: reason}
}

// redFirstJudged returns the report of a run of the changed tests labels on base.
// red are the labels of the tests that failed on the base, and extra holds more keys for the envelope of a red run.
// unjudgedCode is the tier exit code of the first run that judged none of its tests, 0 when every run judged its tests.
// A red test exits 0;
// otherwise a run that judged none exits 1, and every test passing exits gateslot.RedFirstGreenExit.
func redFirstJudged(base string, labels, red []string, unjudgedCode int, extra map[string]any) redFirstReport {
	switch {
	case len(red) > 0:
		return redFirstReport{base: base, labels: labels, red: red, extra: extra}
	case unjudgedCode == 0:
		return redFirstReport{exit: gateslot.RedFirstGreenExit, base: base, labels: labels}
	}
	return redFirstRefusal("the tiers exited %d on the base %s and judged none of %s; "+
		"way forward: mend what the output above names, such as a test that outlives the tier's timeout, then re-run the same command", unjudgedCode, base, strings.Join(labels, ", "))
}

// print writes the report's one envelope to out and returns the report's exit code.
func (r redFirstReport) print(out io.Writer) int {
	message := r.reason
	switch r.exit {
	case 0:
		envelope := map[string]any{"base": r.base, "red_tests": r.red, "tests": r.labels}
		if r.reason != "" {
			envelope["unjudged"] = []string{r.reason}
		}
		maps.Copy(envelope, r.extra)
		return output.Ok(out, envelope)
	case gateslot.RedFirstGreenExit:
		message = fmt.Sprintf("every test the diff adds or changes passed on the base %s: %s; "+
			"a test that passes before the fix does not show the bug; "+
			"way forward: when the change fixes a bug, make a test reach the bug through code the base already has, so it fails there, "+
			"and commit it, then re-run the same command; "+
			"when it fixes no bug, as a change that only adds tests pinning existing behaviour, "+
			"the run's parent records that with `lym loom decision add` under a title opening %q",
			r.base, strings.Join(r.labels, ", "), gateslot.NoBugFixedTitle)
	case gateslot.RedFirstNoTestExit:
		message = fmt.Sprintf("the diff from %s adds or changes no test, so nothing shows the bug failing before the fix; "+
			"way forward: add a test that fails on the merge base and passes with the fix and commit it; "+
			"when the bug has no seam a test can reach, %s", r.base, noSeamWayForward())
	case gateslot.RedFirstUnjudgedExit:
		message += ", so the check cannot judge the tests on the base; way forward: none needed, a red-first gate passes this exit"
	}
	output.Err(out, redFirstVerb+": "+message)
	return r.exit
}

// redFirstLanguage is one language of the hub, with the tiers of a gate key that run its tests.
type redFirstLanguage struct {
	// name is the name of the language's row.
	name string
	// cfg is the gate config's view of the language.
	cfg gateslot.Config
	// tiers are the tier numbers of the key that are of the language, at least one when unjudged is empty.
	tiers []int
	// unjudged says why the language's changed tests cannot run on the base; empty when they can.
	unjudged string
}

// redFirstLanguages returns the languages whose changed tests a red-first call under the key named gate reads.
// They are the hub's languages, then each other one whose tests a tier of the key counts.
// numbers are the key's tiers, each declared.
func redFirstLanguages(cfg gateslot.Config, gate string, numbers []int) []redFirstLanguage {
	names := cfg.HubLanguages()
	own, miscounted := map[string][]int{}, map[string][]int{}
	for _, number := range numbers {
		tier := cfg.Tiers[tierName(number)]
		name := cfg.TestedLanguage(tier)
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
		if cfg.CountsAnotherLanguage(tier) {
			miscounted[name] = append(miscounted[name], number)
		} else {
			own[name] = append(own[name], number)
		}
	}
	languages := make([]redFirstLanguage, len(names))
	for i, name := range names {
		language := redFirstLanguage{name: name, cfg: cfg.ViewOf(name), tiers: own[name]}
		switch {
		case !runsRedFirst(cfg, name):
			language.unjudged = cannotRunOnBase([]string{name})
		case len(own[name]) == 0 && len(miscounted[name]) > 0:
			language.unjudged = fmt.Sprintf("%s counts tests of the %s row but names no scoper; list %s in %s and set %s to %s to have them judged",
				tierNames(miscounted[name]), name, name, gateslot.LanguagesKeyName(), tierKeyName(tierName(miscounted[name][0]), scoperKey), name)
		case len(own[name]) == 0:
			language.unjudged = fmt.Sprintf("no tier of --gate %q is of the %s row", gate, name)
		}
		languages[i] = language
	}
	return languages
}

// runsRedFirst reports whether the changed tests of the row named language can run on a diff's base.
func runsRedFirst(cfg gateslot.Config, language string) bool {
	return redFirstKinds[cfg.ViewOf(language).RedFirstMode()] != nil
}

// cannotRunOnBase returns the reason that red-first cannot run the changed tests of the rows named languages.
func cannotRunOnBase(languages []string) string {
	return "red-first cannot run changed tests of the language row " + strings.Join(languages, " or ") + " on the base"
}

// mayHoldChangedTest reports whether one of changed, worktree-relative slash paths, may hold a test of the language.
// inert reports whether a file counts for no test.
// A language whose tests cannot run counts only the files its row tells are tests, or all its code when it tells none.
// Such a language counts no inert file.
// A row that names no source file may test any file bar these:
// an inert file, and the code and build configuration of another of the hub's languages.
func (l redFirstLanguage) mayHoldChangedTest(inert func(rel string) bool, changed []string) bool {
	row := l.cfg.Language()
	return slices.ContainsFunc(changed, func(rel string) bool {
		if l.unjudged != "" && inert(rel) {
			return false
		}
		if len(row.Files.SourceExtensions) == 0 {
			owned := slices.ContainsFunc(l.cfg.HubLanguageRows(), func(other langtable.Row) bool {
				return other.IsCodeFile(rel) || other.Name != row.Name && other.IsBuildConfig(rel)
			})
			return !owned && !inert(rel)
		}
		if row.DeclaresTestFiles() && row.IsTestFile(rel) {
			return true
		}
		return row.IsCodeFile(rel) && (l.unjudged == "" || !row.DeclaresTestFiles())
	})
}

// languageReport is the report of the red-first run of the language named name.
type languageReport struct {
	name string
	redFirstReport
}

// runLanguagesRedFirst runs the changed tests of each of languages on diff's base and returns one report over them all.
// diff holds the whole call's config and tiers.
// A language no changed file may hold a test of is left out, unless it is the only one.
// A file the working tree no longer holds is no such file.
func runLanguagesRedFirst(ctx context.Context, languages []redFirstLanguage, diff redFirstDiff) redFirstReport {
	present := slices.DeleteFunc(slices.Clone(diff.changed), func(rel string) bool {
		_, err := os.Stat(filepath.Join(diff.root, filepath.FromSlash(rel)))
		return err != nil
	})
	var reports []languageReport
	inert := inertIn(diff.cfg, diff.root)
	for _, language := range languages {
		if len(languages) > 1 && !language.mayHoldChangedTest(inert, present) {
			continue
		}
		report := redFirstCannotJudge(language.unjudged)
		if language.unjudged == "" {
			own := diff
			own.cfg, own.tiers = language.cfg, language.tiers
			report = redFirstKinds[language.cfg.RedFirstMode()](ctx, own)
		}
		// An exit code above 128 is a terminating signal's, which ends the whole call.
		if report.exit > 128 {
			return report
		}
		reports = append(reports, languageReport{name: language.name, redFirstReport: report})
	}
	return joinRedFirstReports(diff.base, reports)
}

// joinRedFirstReports returns the one report of a call whose languages ended with reports on base.
// The first of these ends that a language has is the call's:
// a red test, a refusal, tests the check cannot judge, every test green, and no test.
// A red call lists the languages it did not judge under the envelope's `unjudged`.
// Each red language's failures that show nothing about the bug are listed there too.
// The report of a single language is returned as it is, and a call with none has no test.
func joinRedFirstReports(base string, reports []languageReport) redFirstReport {
	if len(reports) == 1 {
		return reports[0].redFirstReport
	}
	joined := redFirstNoTest(base)
	reasons := map[int][]string{}
	for _, exit := range []int{gateslot.RedFirstGreenExit, gateslot.RedFirstUnjudgedExit, 1, 0} {
		for _, report := range reports {
			if report.exit != exit {
				continue
			}
			joined.exit = exit
			joined.labels = append(joined.labels, report.labels...)
			joined.red = append(joined.red, report.red...)
			if report.reason != "" {
				reasons[exit] = append(reasons[exit], report.name+": "+report.reason)
			}
			if len(report.extra) > 0 {
				if joined.extra == nil {
					joined.extra = map[string]any{}
				}
				maps.Copy(joined.extra, report.extra)
			}
		}
	}
	joined.reason = strings.Join(reasons[joined.exit], "; ")
	if unjudged := slices.Concat(reasons[0], reasons[1], reasons[gateslot.RedFirstUnjudgedExit]); joined.exit == 0 && len(unjudged) > 0 {
		if joined.extra == nil {
			joined.extra = map[string]any{}
		}
		joined.extra["unjudged"] = unjudged
	}
	return joined
}
