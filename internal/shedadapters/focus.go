// focus.go implements RoundFocus, the next-round directive a segment's Bouncer writes and its Burler review row reads.
// It also implements readRoundFocus, the fail-safe reader of the focus file, round-<N>-focus.md.

package shedadapters

import (
	"os"

	"github.com/Knatte18/loomyard/internal/logger"
)

// burlerEngineLabel is the short engine label the focus reader's log lines carry.
const burlerEngineLabel = "burler"

// RoundFocus is the next-round directive a segment's Bouncer writes and its Burler review row reads.
// Both fields are optional, and the zero value means "no directive".
// The round token in the filename names the round the directive is for, not the round that produced it.
// Getting this wrong fails silently: a Bouncer rejecting round N writes the file for round N+1,
// and the seed call writes the file for round 1.
type RoundFocus struct {
	// ExcludeLenses names lenses the next round should skip, carried verbatim from the focus file's exclude_lenses list.
	// It can be non-empty only when the writing Bouncer was told ClusterExcludes; no other Bouncer is asked for the key.
	ExcludeLenses []string
	// DirectivePath is the focus file's own path when the file has a directive to deliver, and empty otherwise.
	// The file has one when its focus list or its prose is non-empty.
	DirectivePath string
}

// readRoundFocus returns the RoundFocus that round's focus file in runDir names.
// name identifies the producer in every warning it logs.
// An absent, unreadable or malformed file yields the zero RoundFocus and a logged warning.
func readRoundFocus(name, runDir string, round int) RoundFocus {
	path := FocusPath(runDir, round)

	content, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			logger.Warn("shedadapters: focus file absent", "producer", name, "engine", burlerEngineLabel, "path", path, "reason", "absent")
			return RoundFocus{}
		}
		logger.Warn("shedadapters: focus file unreadable", "producer", name, "engine", burlerEngineLabel, "path", path, "reason", err.Error())
		return RoundFocus{}
	}

	parsed, err := parseFocus(content)
	if err != nil {
		logger.Warn("shedadapters: focus file malformed", "producer", name, "engine", burlerEngineLabel, "path", path, "reason", err.Error())
		return RoundFocus{}
	}
	// The frontmatter round must agree with the round the filename encodes, FocusPath(runDir, round).
	// A file that disagrees with itself about which round it targets is malformed, so it fails safe like any other.
	if parsed.Round != round {
		logger.Warn("shedadapters: focus file's own round does not match its filename", "producer", name, "engine", burlerEngineLabel, "path", path, "fileRound", round, "frontmatterRound", parsed.Round)
		return RoundFocus{}
	}

	// A well-formed file can have empty lists and no prose, as after an approval.
	// Delivering it would hand the next round an empty document asserting nothing, so its directive stays empty.
	focus := RoundFocus{ExcludeLenses: parsed.ExcludeLenses}
	if len(parsed.Focus) > 0 || parsed.Prose != "" {
		focus.DirectivePath = path
	}
	return focus
}

// excludedLenses returns the lenses of fan that rounds 2 through `through` of the generation in runDir exclude.
// A round k entry is eligible only when round k-1's usage record names fan as its fan;
// the record must also list the lens among the lenses it ran.
// A missing or unreadable record makes every entry of that file ineligible.
// excluded is the union of the eligible entries in first-seen order.
// dropped holds the ineligible entries of round `through`'s own focus file.
func excludedLenses(name, runDir string, through int, fan string) (excluded, dropped []string) {
	seen := map[string]bool{}
	for round := 2; round <= through; round++ {
		entries := readRoundFocus(name, runDir, round).ExcludeLenses
		if len(entries) == 0 {
			continue
		}
		ran := lensesRunUnderFan(name, runDir, round-1, fan)
		for _, lens := range entries {
			if !ran[lens] {
				if round == through {
					dropped = append(dropped, lens)
				}
				continue
			}
			if !seen[lens] {
				seen[lens] = true
				excluded = append(excluded, lens)
			}
		}
	}
	return excluded, dropped
}

// lensesRunUnderFan returns the set of lenses round's usage record lists as run.
// It returns nil when the record is missing or unreadable, carries no recorded fan names, or names a fan other than fan.
func lensesRunUnderFan(name, runDir string, round int, fan string) map[string]bool {
	usage, err := readCompletedRoundUsage(runDir, round)
	if err != nil {
		logger.Warn("shedadapters: usage record unreadable; the next round's lens exclusions are ineligible", "producer", name, "engine", burlerEngineLabel, "round", round, "error", err)
		return nil
	}
	if !usage.FansRecorded || usage.Fan != fan {
		return nil
	}
	ran := make(map[string]bool, len(usage.Lenses))
	for _, lens := range usage.Lenses {
		ran[lens] = true
	}
	return ran
}
