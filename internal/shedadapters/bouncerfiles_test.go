package shedadapters

import (
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// bouncerFileParsers are the three top-level parsers of the bouncer file contracts, each reduced to
// the error it returns and a summary of the fields its own frontmatter carries plus its prose.
var bouncerFileParsers = map[string]func(content []byte) (summary, prose string, err error){
	"verdict": func(content []byte) (string, string, error) {
		verdict, rationale, err := parseVerdict(content)
		return string(verdict) + "/" + rationale, frontmatterProse(content), err
	},
	"ledger": func(content []byte) (string, string, error) {
		lf, err := parseLedger(content)
		return "round " + strconv.Itoa(lf.Round), lf.Prose, err
	},
	"focus": func(content []byte) (string, string, error) {
		ff, err := parseFocus(content)
		return "round " + strconv.Itoa(ff.Round), ff.Prose, err
	},
}

// TestParseCommonRules exercises the frontmatter-delimiter rules shared by all three file contracts.
// It drives each of the three top-level parsers, so a regression in the shared
// splitFrontmatter/frontmatterProse helpers is caught whichever parser exposed it.
func TestParseCommonRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{
			name:    "missing opening delimiter",
			content: "round: 1\n---\n",
			wantErr: "must open with a \"---\" frontmatter delimiter line",
		},
		{
			name:    "missing closing delimiter",
			content: "---\nround: 1\n",
			wantErr: "missing its closing \"---\" delimiter line",
		},
		{
			name:    "empty frontmatter",
			content: "---\n\n---\nprose\n",
			wantErr: "frontmatter is empty",
		},
		{
			name:    "invalid YAML",
			content: "---\nround: [unterminated\n---\n",
			wantErr: "frontmatter is not valid YAML",
		},
	}
	for kind, parse := range bouncerFileParsers {
		for _, tt := range tests {
			t.Run(kind+"/"+tt.name, func(t *testing.T) {
				t.Parallel()
				_, _, err := parse([]byte(tt.content))
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %q does not contain %q", err.Error(), tt.wantErr)
				}
				if !strings.HasPrefix(err.Error(), "bouncer: "+kind+" file") {
					t.Fatalf("error %q is missing the bouncer %s-kind prefix", err.Error(), kind)
				}
			})
		}
	}
}

func TestParseVerdictSpecific(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name      string
		content   string
		wantV     bouncerVerdict
		wantProse string
		wantErr   string
	}{
		{
			name:      "CONVERGED accepted with an unknown key, and CRLF prose reads as LF",
			content:   "---\nverdict: CONVERGED\nrationale: looks good\nunknown_key: noise\n---\r\nline one\r\nline two\r\n",
			wantV:     verdictConverged,
			wantProse: "line one\nline two",
		},
		{name: "CONTINUE accepted", content: "---\nverdict: CONTINUE\nrationale: needs work\n---\n", wantV: verdictContinue},
		{name: "CIRCLING accepted", content: "---\nverdict: CIRCLING\nrationale: no progress\n---\n", wantV: verdictCircling},
		{name: "legacy APPROVED rejected", content: "---\nverdict: APPROVED\nrationale: looks good\n---\n", wantErr: "verdict must be exactly"},
		{name: "whitespace-only rationale rejected", content: "---\nverdict: CONVERGED\nrationale: \"   \"\n---\n", wantErr: "missing a non-empty rationale"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, _, err := parseVerdict([]byte(tt.content))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if v != tt.wantV {
				t.Fatalf("verdict = %q, want %q", v, tt.wantV)
			}
			if got := frontmatterProse([]byte(tt.content)); got != tt.wantProse {
				t.Errorf("prose = %q, want %q", got, tt.wantProse)
			}
		})
	}
}

func TestParseLedgerSpecific(t *testing.T) {
	tiergate.Require(t, 0)
	// entry wraps the lines that follow a ledger entry's status in a one-entry ledger.
	entry := func(tail string) string {
		return "---\nround: 1\nledger:\n  - key: finding-1\n    rounds: [1]\n    status: open\n" + tail + "---\n"
	}
	tests := []struct {
		name         string
		content      string
		wantClass    burlerengine.Class
		wantSeverity burlerengine.Severity
		wantFix      string
		wantErr      string
	}{
		{name: "empty key rejected", content: "---\nround: 1\nledger:\n  - key: \"\"\n    rounds: [1]\n    status: open\n---\n", wantErr: "empty key"},
		{name: "empty rounds list rejected", content: "---\nround: 1\nledger:\n  - key: finding-1\n    rounds: []\n    status: open\n---\n", wantErr: "empty rounds list"},
		{name: "zero round member rejected", content: "---\nround: 1\nledger:\n  - key: finding-1\n    rounds: [0]\n    status: open\n---\n", wantErr: "non-positive round number"},
		{name: "status outside vocabulary rejected", content: "---\nround: 1\nledger:\n  - key: finding-1\n    rounds: [1]\n    status: pending\n---\n", wantErr: "want exactly \"open\" or \"resolved\""},
		{name: "zero round rejected", content: "---\nround: 0\nledger: []\n---\n", wantErr: "round must be a positive integer"},
		{name: "neither class nor severity parses with both empty", content: entry("")},
		{
			name:         "class, severity and an unknown fix tag are kept",
			content:      entry("    class: design\n    severity: MEDIUM\n    fix: sideways\n"),
			wantClass:    burlerengine.ClassDesign,
			wantSeverity: burlerengine.SeverityMedium,
			wantFix:      "sideways",
		},
		{name: "class outside vocabulary names the key", content: entry("    class: nonsense\n    severity: LOW\n"), wantErr: `entry "finding-1" has class "nonsense"`},
		{name: "severity outside vocabulary names the key", content: entry("    class: scope\n    severity: HUGE\n"), wantErr: `entry "finding-1" has severity "HUGE"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lf, err := parseLedger([]byte(tt.content))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := lf.Entries[0]; got.Class != tt.wantClass || got.Severity != tt.wantSeverity || got.Fix != tt.wantFix {
				t.Fatalf("entry class/severity/fix = %q/%q/%q, want %q/%q/%q", got.Class, got.Severity, got.Fix, tt.wantClass, tt.wantSeverity, tt.wantFix)
			}
		})
	}
}

// TestRecordedVerdict_LedgerRoundMustMatchItsOwnFilename pins this rule:
// a ledger file whose round: field disagrees with its filename's round is not trusted as "this round has been judged".
func TestRecordedVerdict_LedgerRoundMustMatchItsOwnFilename(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("MatchingRoundIsTrusted", func(t *testing.T) {
		dir := t.TempDir()
		writeVerdictAndLedger(t, dir, 3, 3)

		verdict, _, judged := recordedVerdict(dir, 3)
		if !judged {
			t.Fatalf("recordedVerdict(round 3) judged = false; want true (a ledger whose own round agrees with its filename)")
		}
		if verdict != verdictConverged {
			t.Errorf("recordedVerdict(round 3) verdict = %q; want %q", verdict, verdictConverged)
		}
	})

	t.Run("MismatchedRoundIsNotTrusted", func(t *testing.T) {
		dir := t.TempDir()
		// The ledger file lands at the path ledgerPath(dir, 3) returns, but its own frontmatter claims round: 1.
		// That is the shape a judge produces when it writes the wrong round into a file at the right path.
		writeVerdictAndLedger(t, dir, 3, 1)

		_, _, judged := recordedVerdict(dir, 3)
		if judged {
			t.Error("recordedVerdict(round 3) judged = true; want false -- the ledger's own round: 1 disagrees with its filename's round 3, so it must not be trusted as round 3's judgment")
		}
	})
}
