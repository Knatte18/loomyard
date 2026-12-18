// escalation.go defines the escalation record a Bouncer leaves when it hands a round to the run's parent.
// The record is a brief file with Go-owned frontmatter over the rendered brief, and a one-line parent notice file.
// The `circling` verbs read the cause to settle an escalation of any of the five causes.

package shedadapters

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"gopkg.in/yaml.v3"
)

// EscalationCause names why a Bouncer escalated a round to the parent.
// `hard-cap` is a round at or past its perch's hard cap with a design-wrong finding open, or a recorded continue there.
// `decision` is a round whose accepted review holds a finding the review cannot settle itself.
// It needs a call from the arbiter and, when the arbiter hands it on, from the run's parent.
// `stalemate` is a round whose review target stayed unchanged for the configured number of rounds in a row,
// or a round whose fixer deferred a carried finding it also deferred in the round before.
type EscalationCause string

// The five legal EscalationCause spellings.
const (
	EscalationCircling  EscalationCause = "circling"
	EscalationBudget    EscalationCause = "budget"
	EscalationHardCap   EscalationCause = "hard-cap"
	EscalationDecision  EscalationCause = "decision"
	EscalationStalemate EscalationCause = "stalemate"
)

// parentTextEngine is the engine the texts for the run's parent are read for.
// It is none, since the Bouncer does not know the parent's engine.
// Such a text may therefore include fragments but no engine block.
const parentTextEngine = ""

// valid reports whether c is one of the five legal EscalationCause spellings.
func (c EscalationCause) valid() bool {
	return c == EscalationCircling || c == EscalationBudget || c == EscalationHardCap || c == EscalationDecision || c == EscalationStalemate
}

// ErrEscalationMalformed reports that a round's escalation record is present but unreadable as a record.
// Its frontmatter is missing or invalid, or its round disagrees with its filename,
// or its cause is not one of the five values.
// A failure to read the file at all is a plain I/O error and never wraps it.
var ErrEscalationMalformed = errors.New("shedadapters: escalation record is malformed")

// escalationHeader mirrors an escalation file's YAML frontmatter.
// Unreadable, LiveRed and AtHardCap carry the round's escalationState.
// Every record is written with the first two keys, so a nil one marks a record that never recorded the state.
// AtHardCap is written only when set, so a record that lacks it has it unset.
// AwaitsOperator is never written.
// An older build set it at a round at or past its perch's hard cap, and it reads as AtHardCap does.
type escalationHeader struct {
	Round          int    `yaml:"round"`
	Cause          string `yaml:"cause"`
	Unreadable     *bool  `yaml:"unreadable"`
	LiveRed        *bool  `yaml:"live_red"`
	AtHardCap      bool   `yaml:"at_hard_cap,omitempty"`
	AwaitsOperator bool   `yaml:"awaits_operator,omitempty"`
}

// escalationState is what the Bouncer knew of a round's inputs when it escalated the round.
type escalationState struct {
	// unreadable reports that an input the escalation turns on could not be read:
	// the live state, or the round's review, ledger, previous decision or previous ledger.
	unreadable bool
	// liveRed reports that the round's live gate was red.
	liveRed bool
	// atHardCap reports that the round is at or past its perch's hard cap.
	atHardCap bool
}

// writeEscalation writes round's escalation brief file and, when notice is non-empty, its parent notice file.
// The frontmatter carries state beside the round and cause.
// It is written even when brief is empty, so a failed render still leaves the record the `circling` verbs read.
func writeEscalation(runDir string, round int, cause EscalationCause, brief, notice string, state escalationState) error {
	if !cause.valid() {
		return fmt.Errorf("shedadapters: escalation cause must be %q, %q, %q, %q or %q, got %q", EscalationCircling, EscalationBudget, EscalationHardCap, EscalationDecision, EscalationStalemate, cause)
	}
	headerBytes, err := yaml.Marshal(escalationHeader{Round: round, Cause: string(cause), Unreadable: &state.unreadable, LiveRed: &state.liveRed, AtHardCap: state.atHardCap})
	if err != nil {
		return fmt.Errorf("bouncer: render escalation frontmatter: %w", err)
	}
	content := append(append([]byte("---\n"), headerBytes...), []byte("---\n")...)
	if brief != "" {
		content = append(content, []byte(brief)...)
	}
	path := escalationPath(runDir, round)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return fmt.Errorf("shedadapters: write escalation %s: %w", path, err)
	}
	if notice == "" {
		return nil
	}
	noticePath := parentNoticePath(runDir, round)
	if err := os.WriteFile(noticePath, []byte(notice), 0o644); err != nil {
		return fmt.Errorf("shedadapters: write parent notice %s: %w", noticePath, err)
	}
	return nil
}

// readEscalation reads round's escalation record, returning the cause, the notice text, and whether a record exists.
// The notice is empty when its file is absent.
// A present record that is malformed is an error:
// the round must match the filename and the cause must be one of the five values.
func readEscalation(runDir string, round int) (EscalationCause, string, bool, error) {
	header, exists, err := readEscalationHeader(runDir, round)
	if err != nil || !exists {
		return "", "", exists, err
	}
	cause := EscalationCause(header.Cause)
	noticePath := parentNoticePath(runDir, round)
	notice, err := os.ReadFile(noticePath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return cause, "", true, nil
		}
		return "", "", true, fmt.Errorf("shedadapters: read parent notice %s: %w", noticePath, err)
	}
	return cause, string(notice), true, nil
}

// readEscalationHeader reads and checks the frontmatter of round's escalation record, and whether the record exists.
// A present record that is malformed is an error wrapping ErrEscalationMalformed.
func readEscalationHeader(runDir string, round int) (escalationHeader, bool, error) {
	path := escalationPath(runDir, round)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return escalationHeader{}, false, nil
		}
		return escalationHeader{}, false, fmt.Errorf("shedadapters: read escalation %s: %w", path, err)
	}
	malformed := func(err error) error { return fmt.Errorf("%w: %s: %w", ErrEscalationMalformed, path, err) }
	header, err := splitFrontmatter(raw, "escalation")
	if err != nil {
		return escalationHeader{}, true, malformed(err)
	}
	var parsed escalationHeader
	if err := yaml.Unmarshal([]byte(header), &parsed); err != nil {
		return escalationHeader{}, true, malformed(fmt.Errorf("bouncer: escalation frontmatter is not valid YAML: %w", err))
	}
	if parsed.Round != round {
		return escalationHeader{}, true, malformed(fmt.Errorf("bouncer: escalation round %d disagrees with its filename's round %d", parsed.Round, round))
	}
	if !EscalationCause(parsed.Cause).valid() {
		return escalationHeader{}, true, malformed(fmt.Errorf("bouncer: escalation cause must be %q, %q, %q, %q or %q, got %q", EscalationCircling, EscalationBudget, EscalationHardCap, EscalationDecision, EscalationStalemate, parsed.Cause))
	}
	return parsed, true, nil
}
