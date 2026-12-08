// config_test.go — tier0 unit tests for landingshed.LoadConfig.
//
// Seeds a bare t.TempDir() with just a _lym/config/landing.yaml file: no real hub, no git spawn.

package landingshed

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// seedLandingConfig creates <baseDir>/_lym/config/landing.yaml with the given contents.
func seedLandingConfig(t *testing.T, baseDir, contents string) {
	t.Helper()
	configDir := filepath.Join(baseDir, "_lym", "config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", configDir, err)
	}
	cfgPath := filepath.Join(configDir, "landing.yaml")
	if err := os.WriteFile(cfgPath, []byte(contents), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", cfgPath, err)
	}
}

// TestLoadConfig_TemplateDefaults verifies the template's default values round-trip.
// It covers the single-entry base-branch list, the squash default and the Describe-related keys.
//
//testtiming:keep pins the template default values and that a hub file holding the retired keys loads, which TestLoadConfig_InvalidKeys never asserts
func TestLoadConfig_TemplateDefaults(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	baseDir := t.TempDir()
	seedLandingConfig(t, baseDir, ConfigTemplate())

	cfg, err := LoadConfig(configengine.Dirs{Board: baseDir}, "landing")
	if err != nil {
		t.Fatalf("LoadConfig(%q, \"landing\") = _, %v; want nil error", baseDir, err)
	}
	if len(cfg.DeployBranches) != 1 || cfg.DeployBranches[0] != "main" {
		t.Errorf("cfg.DeployBranches = %v; want [\"main\"]", cfg.DeployBranches)
	}
	if !cfg.Squash {
		t.Error("cfg.Squash = false; want true")
	}
	if cfg.Conflict != "opus[high]" {
		t.Errorf("cfg.Conflict = %q; want %q", cfg.Conflict, "opus[high]")
	}
	if cfg.ConflictTimeoutMin != 60 {
		t.Errorf("cfg.ConflictTimeoutMin = %d; want %d", cfg.ConflictTimeoutMin, 60)
	}
	if cfg.Describe != "sonnet[medium]" {
		t.Errorf("cfg.Describe = %q; want %q", cfg.Describe, "sonnet[medium]")
	}
	if cfg.DescribeTimeoutMin != 30 {
		t.Errorf("cfg.DescribeTimeoutMin = %d; want 30", cfg.DescribeTimeoutMin)
	}
	if cfg.DescribeReview != "sonnet[medium]" || cfg.DescribeReviewTimeoutMin != 15 {
		t.Errorf("cfg.DescribeReview, cfg.DescribeReviewTimeoutMin = %q, %d; want %q, 15", cfg.DescribeReview, cfg.DescribeReviewTimeoutMin, "sonnet[medium]")
	}
	for _, line := range []string{"Built by LoomYard.", "Run lym loom resume.", "The Sketch says so.", "Item 3 of the task.", "The parent recorded it."} {
		if !slices.ContainsFunc(cfg.ForbiddenTerms(), func(p *regexp.Regexp) bool { return p.MatchString(line) }) {
			t.Errorf("cfg.ForbiddenTerms() matches no pattern in %q; want the template's terms to refuse it", line)
		}
	}
	for _, line := range []string{"The sketch of a design.", "The lymph node.", "Ship the parser."} {
		if slices.ContainsFunc(cfg.ForbiddenTerms(), func(p *regexp.Regexp) bool { return p.MatchString(line) }) {
			t.Errorf("cfg.ForbiddenTerms() matches %q; want the template's terms to admit it", line)
		}
	}
	if !cfg.Credit {
		t.Error("cfg.Credit = false; want true")
	}
	if cfg.CreditHeading != "Created using" {
		t.Errorf("cfg.CreditHeading = %q; want %q", cfg.CreditHeading, "Created using")
	}
	if want := "LoomYard https://github.com/Knatte18/loomyard"; cfg.CreditLoomYard != want {
		t.Errorf("cfg.CreditLoomYard = %q; want %q", cfg.CreditLoomYard, want)
	}
	if want := map[string]string{"claude": "Claude Code <noreply@anthropic.com>", "codex": "Codex https://github.com/openai/codex"}; !maps.Equal(cfg.CreditEngines, want) {
		t.Errorf("cfg.CreditEngines = %v; want %v", cfg.CreditEngines, want)
	}
	if cfg.Deploy != "" {
		t.Errorf("cfg.Deploy = %q; want empty", cfg.Deploy)
	}
	if cfg.ParentLockIdleReleaseMin != 10 {
		t.Errorf("cfg.ParentLockIdleReleaseMin = %d; want 10", cfg.ParentLockIdleReleaseMin)
	}
	if cfg.Fixer != "opus[high]" {
		t.Errorf("cfg.Fixer = %q; want %q", cfg.Fixer, "opus[high]")
	}
	if cfg.FixerTimeoutMin != 60 {
		t.Errorf("cfg.FixerTimeoutMin = %d; want 60", cfg.FixerTimeoutMin)
	}
	if cfg.ParentAlignFixAttempts != 2 {
		t.Errorf("cfg.ParentAlignFixAttempts = %d; want 2", cfg.ParentAlignFixAttempts)
	}
	if cfg.FinalizeFixAttempts != 2 {
		t.Errorf("cfg.FinalizeFixAttempts = %d; want 2", cfg.FinalizeFixAttempts)
	}
	if cfg.FinalizeFixMaxLines != 40 {
		t.Errorf("cfg.FinalizeFixMaxLines = %d; want 40", cfg.FinalizeFixMaxLines)
	}
	if cfg.PRReviewer != "opus[high]" {
		t.Errorf("cfg.PRReviewer = %q; want %q", cfg.PRReviewer, "opus[high]")
	}
	if cfg.BatchMax != 4 {
		t.Errorf("cfg.BatchMax = %d; want 4", cfg.BatchMax)
	}
	if cfg.BatchWaitMin != 10 {
		t.Errorf("cfg.BatchWaitMin = %d; want 10", cfg.BatchWaitMin)
	}
	if cfg.BatchRestartMin != 3 {
		t.Errorf("cfg.BatchRestartMin = %d; want 3", cfg.BatchRestartMin)
	}
	retiredKeys := []string{"publish_verify", "co_authored_by", "trailer_text", "engine_trailers", "finalize_lost_races"}
	for _, key := range retiredKeys {
		if strings.Contains(ConfigTemplate(), key) {
			t.Errorf("ConfigTemplate() holds %s; want the retired key gone from the template", key)
		}
	}

	retiredDir := t.TempDir()
	seedLandingConfig(t, retiredDir, ConfigTemplate()+"publish_verify: go test -tags tmux ./...\nco_authored_by: Someone <s@x>\ntrailer_text: Fixed\nengine_trailers:\n  claude: \"Co-Authored-By: Someone <s@x>\"\nfinalize_lost_races: 2\n")
	retired, err := LoadConfig(configengine.Dirs{Board: retiredDir}, "landing")
	if err != nil {
		t.Fatalf("LoadConfig() over a file holding the retired keys %v = _, %v; want nil error", retiredKeys, err)
	}
	if retired.Conflict != cfg.Conflict {
		t.Errorf("retired-key file cfg.Conflict = %q; want %q", retired.Conflict, cfg.Conflict)
	}
	if !maps.Equal(retired.CreditEngines, cfg.CreditEngines) {
		t.Errorf("retired-key file cfg.CreditEngines = %v; want the template's %v", retired.CreditEngines, cfg.CreditEngines)
	}
	if retired.BatchMax != cfg.BatchMax {
		t.Errorf("retired-key file cfg.BatchMax = %d; want %d", retired.BatchMax, cfg.BatchMax)
	}

	board, anchor := t.TempDir(), t.TempDir()
	seedLandingConfig(t, board, ConfigTemplate())
	writeLocalLandingConfig(t, anchor, "finalize_lost_races: 2\n")
	_, err = LoadConfig(configengine.Dirs{Anchor: anchor, Board: board}, "landing")
	if !errors.Is(err, configengine.ErrInvalid) || !strings.Contains(err.Error(), "finalize_lost_races") {
		t.Errorf("LoadConfig() over a local finalize_lost_races error = %v; want ErrInvalid naming the key", err)
	}
}

// TestConfig_BatchSize verifies the batch size is the configured count, and 1 for a value below 1.
func TestConfig_BatchSize(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		batchMax int
		want     int
	}{
		{4, 4},
		{1, 1},
		{0, 1},
		{-3, 1},
	}
	for _, tt := range tests {
		if got := (Config{BatchMax: tt.batchMax}).BatchSize(); got != tt.want {
			t.Errorf("Config{BatchMax: %d}.BatchSize() = %d; want %d", tt.batchMax, got, tt.want)
		}
	}
}

// TestConfig_BatchWaitAndRestart verifies the batch wait and the batch restart window are the configured minutes.
// Each is none for a value below 0.
func TestConfig_BatchWaitAndRestart(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		minutes int
		want    time.Duration
	}{
		{10, 10 * time.Minute},
		{0, 0},
		{-2, 0},
	}
	for _, tt := range tests {
		if got := (Config{BatchWaitMin: tt.minutes}).BatchWait(); got != tt.want {
			t.Errorf("Config{BatchWaitMin: %d}.BatchWait() = %v; want %v", tt.minutes, got, tt.want)
		}
		if got := (Config{BatchRestartMin: tt.minutes}).BatchRestart(); got != tt.want {
			t.Errorf("Config{BatchRestartMin: %d}.BatchRestart() = %v; want %v", tt.minutes, got, tt.want)
		}
	}
}

// TestConfig_IdleRelease verifies the idle bound is the configured minutes.
// A value below 1 reads as the default.
func TestConfig_IdleRelease(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		minutes int
		want    time.Duration
	}{
		{10, 10 * time.Minute},
		{3, 3 * time.Minute},
		{0, 10 * time.Minute},
		{-1, 10 * time.Minute},
	}
	for _, tt := range tests {
		if got := (Config{ParentLockIdleReleaseMin: tt.minutes}).IdleRelease(); got != tt.want {
			t.Errorf("Config{ParentLockIdleReleaseMin: %d}.IdleRelease() = %v; want %v", tt.minutes, got, tt.want)
		}
	}
}

// TestConfig_CreditBlock verifies the credit block's shape:
// the heading, then the LoomYard item, then one item per engine that ran, in name order.
// Empty or whitespace-only text and an engine with no entry drop out,
// and the whole block drops when credit is off or no item remains.
func TestConfig_CreditBlock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	engines := map[string]string{"alpha": "Alpha <a@x>\n", "beta": "Beta <b@x>", "blank": "  "}
	full := Config{Credit: true, CreditHeading: "Created using\n", CreditLoomYard: "LoomYard https://x/loomyard", CreditEngines: engines}
	withoutLoomYard := full
	withoutLoomYard.CreditLoomYard = " "
	withoutHeading := full
	withoutHeading.CreditHeading = ""
	off := full
	off.Credit = false
	tests := []struct {
		name       string
		cfg        Config
		enginesRun []string
		want       string
	}{
		{"HeadingLoomYardThenEnginesInNameOrder", full, []string{"beta", "alpha"}, "Created using\n - LoomYard https://x/loomyard\n - Alpha <a@x>\n - Beta <b@x>"},
		{"EngineThatDidNotRunAddsNothing", full, []string{"beta"}, "Created using\n - LoomYard https://x/loomyard\n - Beta <b@x>"},
		{"EngineWithoutEntryOrWithBlankTextAddsNothing", full, []string{"gamma", "blank"}, "Created using\n - LoomYard https://x/loomyard"},
		{"EngineNamedTwiceAddsOneLine", full, []string{"alpha", "alpha"}, "Created using\n - LoomYard https://x/loomyard\n - Alpha <a@x>"},
		{"NoEngineRanKeepsLoomYard", full, nil, "Created using\n - LoomYard https://x/loomyard"},
		{"EmptyLoomYardAddsNoLine", withoutLoomYard, []string{"alpha"}, "Created using\n - Alpha <a@x>"},
		{"EmptyHeadingLeavesItemsAlone", withoutHeading, []string{"alpha"}, " - LoomYard https://x/loomyard\n - Alpha <a@x>"},
		{"NoItemLineIsEmpty", withoutLoomYard, nil, ""},
		{"CreditOffIsEmpty", off, []string{"alpha"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.cfg.CreditBlock(tt.enginesRun); got != tt.want {
				t.Errorf("CreditBlock(%v) = %q; want %q", tt.enginesRun, got, tt.want)
			}
		})
	}
}

// TestLoadConfig_InvalidKeys verifies that LoadConfig fails loud at load time on a hand-edited landing.yaml:
// an ungrammatical model spec, or a landing.credit_engines key naming no engine.
// The error names the key, rather than the value being silently carried into the site that reads it.
func TestLoadConfig_InvalidKeys(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const wellFormed = "deploy_branches: [\"main\"]\nsquash: true\nconflict: opus[high]\nconflict_timeout_min: 60\n" +
		"describe: sonnet[medium]\ndescribe_timeout_min: 30\ndescribe_review_timeout_min: 15\nfixer: opus[high]\nfixer_timeout_min: 60\nparent_align_fix_attempts: 2\n" +
		"finalize_fix_attempts: 2\nfinalize_fix_max_lines: 40\nfinalize_fix_review_rounds: 3\ncredit_engines:\n  claude: \"Claude Code <noreply@anthropic.com>\"\n"
	cases := []struct {
		name, valid, invalid, key string
	}{
		{"malformed conflict", "conflict: opus[high]", "conflict: \"opus[high\"", "conflict"},
		{"malformed describe", "describe: sonnet[medium]", "describe: \"sonnet[medium\"", "describe"},
		{"malformed describe review", "describe: sonnet[medium]", "describe: sonnet[medium]\ndescribe_review: \"sonnet[medium\"", "describe_review"},
		{"describe review timeout below 1", "describe_review_timeout_min: 15", "describe_review_timeout_min: 0", "describe_review_timeout_min"},
		{"forbidden term that is no regular expression", "describe_timeout_min: 30", "describe_timeout_min: 30\ndescribe_forbidden_terms: ['(']", "describe_forbidden_terms"},
		{"forbidden term that matches the empty string", "describe_timeout_min: 30", "describe_timeout_min: 30\ndescribe_forbidden_terms: ['lym|']", "matches the empty string"},
		{"forbidden term that matches empty at a word boundary", "describe_timeout_min: 30", "describe_timeout_min: 30\ndescribe_forbidden_terms: ['\\b|lym']", "matches the empty string"},
		{"credit_engines key naming no engine", "  claude:", "  claud:", "credit_engines.claud"},
		{"malformed pr_reviewer", "fixer: opus[high]", "fixer: opus[high]\npr_reviewer: \"opus[high\"", "pr_reviewer"},
		{"malformed fixer", "fixer: opus[high]", "fixer: \"opus[high\"", "fixer"},
		{"fixer timeout below 1", "fixer_timeout_min: 60", "fixer_timeout_min: 0", "fixer_timeout_min"},
		{"parent align fix attempts below 1", "parent_align_fix_attempts: 2", "parent_align_fix_attempts: 0", "parent_align_fix_attempts"},
		{"finalize fix attempts below 1", "finalize_fix_attempts: 2", "finalize_fix_attempts: 0", "finalize_fix_attempts"},
		{"finalize fix max lines below 1", "finalize_fix_max_lines: 40", "finalize_fix_max_lines: 0", "finalize_fix_max_lines"},
		{"finalize fix review rounds below 1", "finalize_fix_review_rounds: 3", "finalize_fix_review_rounds: 0", "finalize_fix_review_rounds"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			baseDir := t.TempDir()
			seedLandingConfig(t, baseDir, strings.Replace(wellFormed, tc.valid, tc.invalid, 1))
			_, err := LoadConfig(configengine.Dirs{Board: baseDir}, "landing")
			if err == nil {
				t.Fatal("LoadConfig() = _, nil; want non-nil error")
			}
			if !strings.Contains(err.Error(), tc.key) {
				t.Errorf("LoadConfig() error = %q; want it to name %q", err.Error(), tc.key)
			}
		})
	}

	t.Run("a local conflict wins over the hub file's", func(t *testing.T) {
		t.Parallel()

		board, anchor := t.TempDir(), t.TempDir()
		seedLandingConfig(t, board, ConfigTemplate())
		writeLocalLandingConfig(t, anchor, "conflict: sonnet[high]\n")

		cfg, err := LoadConfig(configengine.Dirs{Anchor: anchor, Board: board}, "landing")
		if err != nil {
			t.Fatalf("LoadConfig() = _, %v; want nil error", err)
		}
		if cfg.Conflict != "sonnet[high]" {
			t.Errorf("cfg.Conflict = %q; want %q", cfg.Conflict, "sonnet[high]")
		}
	})

	t.Run("a local pr_reviewer wins over the hub file's", func(t *testing.T) {
		t.Parallel()

		board, anchor := t.TempDir(), t.TempDir()
		seedLandingConfig(t, board, ConfigTemplate())
		writeLocalLandingConfig(t, anchor, "pr_reviewer: sonnet[high]\n")

		cfg, err := LoadConfig(configengine.Dirs{Anchor: anchor, Board: board}, "landing")
		if err != nil {
			t.Fatalf("LoadConfig() = _, %v; want nil error", err)
		}
		if cfg.PRReviewer != "sonnet[high]" {
			t.Errorf("cfg.PRReviewer = %q; want %q", cfg.PRReviewer, "sonnet[high]")
		}
	})

	retiredLocalKeys := []struct{ key, line string }{
		{"publish_verify", "publish_verify: rm -rf .\n"},
	}
	for _, tc := range retiredLocalKeys {
		t.Run("a local "+tc.key+" is refused naming the local file and the key", func(t *testing.T) {
			t.Parallel()

			board, anchor := t.TempDir(), t.TempDir()
			seedLandingConfig(t, board, ConfigTemplate())
			localPath := writeLocalLandingConfig(t, anchor, tc.line)

			_, err := LoadConfig(configengine.Dirs{Anchor: anchor, Board: board}, "landing")
			if !errors.Is(err, configengine.ErrInvalid) {
				t.Fatalf("LoadConfig() error = %v; want ErrInvalid", err)
			}
			for _, want := range []string{localPath, tc.key} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("LoadConfig() error = %q; want it to contain %q", err.Error(), want)
				}
			}
		})
	}
}

// writeLocalLandingConfig writes contents as anchor's local landing override and returns its path.
// anchor gets its config and scratch directories so the layered load sees an initialised worktree.
func writeLocalLandingConfig(t *testing.T, anchor, contents string) string {
	t.Helper()
	for _, dir := range []string{configengine.ConfigDir(anchor), configengine.ScratchDir(anchor)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", dir, err)
		}
	}
	localPath := configengine.LocalFile(anchor, "landing")
	if err := os.WriteFile(localPath, []byte(contents), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", localPath, err)
	}
	return localPath
}

// TestLoadConfig_NotInitialized verifies that an uninitialized baseDir yields the recovery hint.
// An absent config file is an error rather than a degrading default, as the strict loader intends.
func TestLoadConfig_NotInitialized(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	baseDir := t.TempDir()

	_, err := LoadConfig(configengine.Dirs{Board: baseDir}, "landing")
	if err == nil {
		t.Fatal("LoadConfig() = _, nil; want non-nil error for uninitialized baseDir")
	}
	want := `not initialized here; run "lym fabric reconcile"; a session lym refuses the verb from reports status: FAILED and the orch runs it`
	if err.Error() != want {
		t.Errorf("LoadConfig() error = %q; want %q", err.Error(), want)
	}
}

// TestLoadConfig_OptionalStringKeys verifies that each optional string landing key loads as written.
// A landing.yaml that omits one of them loads the template's empty value.
func TestLoadConfig_OptionalStringKeys(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const withoutKeys = "deploy_branches: [\"main\"]\nsquash: true\nconflict: opus[high]\nconflict_timeout_min: 60\n" +
		"describe: sonnet[medium]\ndescribe_timeout_min: 30\n"
	cases := []struct {
		name, contents, want string
		field                func(Config) string
	}{
		{"credit_heading set", withoutKeys + "credit_heading: Made with\n", "Made with", func(c Config) string { return c.CreditHeading }},
		{"credit_engines empty names no engine", withoutKeys + "credit_engines: {}\n", "map[]", func(c Config) string { return fmt.Sprint(c.CreditEngines) }},
		{"deploy set", withoutKeys + "deploy: ./update-plugins.sh\n", "./update-plugins.sh", func(c Config) string { return c.Deploy }},
		{"deploy absent", withoutKeys, "", func(c Config) string { return c.Deploy }},
		{"describe_review empty runs no reviewer", withoutKeys + "describe_review: \"\"\n", "", func(c Config) string { return c.DescribeReview }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			baseDir := t.TempDir()
			seedLandingConfig(t, baseDir, tc.contents)
			cfg, err := LoadConfig(configengine.Dirs{Board: baseDir}, "landing")
			if err != nil {
				t.Fatalf("LoadConfig() = _, %v; want nil error", err)
			}
			if got := tc.field(cfg); got != tc.want {
				t.Errorf("%s = %q; want %q", tc.name, got, tc.want)
			}
		})
	}
}
