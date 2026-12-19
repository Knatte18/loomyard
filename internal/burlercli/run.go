// run.go implements the `run` burler verb, which maps a profile file and its flags onto one review and fix round.
// The verb calls burlerengine.Engine.Review, then burlerengine.Engine.Fix when the review reached done,
// and it prints both results as one JSON envelope.
// It also owns decodeProfile, the strict YAML decode of a profile file into burlerengine.Profile.

package burlercli

import (
	"bytes"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/cliwire"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// fileSetYAML holds one file set of a profile: its paths and the instructions for reading them.
type fileSetYAML struct {
	Paths        []string `yaml:"paths"`
	Instructions string   `yaml:"instructions"`
}

// profileYAML is the top-level shape of a profile file, with kebab-case keys.
type profileYAML struct {
	Target            fileSetYAML `yaml:"target"`
	Fasit             fileSetYAML `yaml:"fasit"`
	Rubric            string      `yaml:"rubric"`
	FixScope          string      `yaml:"fix-scope"`
	ToolUse           bool        `yaml:"tool-use"`
	ClusterFan        string      `yaml:"cluster-fan"`
	FixFan            string      `yaml:"fix-fan"`
	ReviewPath        string      `yaml:"review-path"`
	FixerReportPath   string      `yaml:"fixer-report-path"`
	PriorReviews      []string    `yaml:"prior-reviews"`
	PriorFixerReports []string    `yaml:"prior-fixer-reports"`
	// LanguageSkills stays a raw node so decodeProfile can refuse a non-boolean with an error naming the key.
	LanguageSkills yaml.Node `yaml:"language-skills"`
}

// decodeProfile strictly decodes a profile file into burlerengine.Profile.
// It sets Decoder.KnownFields(true), so a key the profile does not declare is an error.
// Content validation is left to Profile.validate.
func decodeProfile(data []byte) (burlerengine.Profile, error) {
	var parsed profileYAML

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&parsed); err != nil {
		return burlerengine.Profile{}, fmt.Errorf("burler: profile YAML: %w", err)
	}

	var languageSkills bool
	if parsed.LanguageSkills.Kind != 0 {
		if parsed.LanguageSkills.Kind != yaml.ScalarNode || parsed.LanguageSkills.ShortTag() != "!!bool" {
			return burlerengine.Profile{}, fmt.Errorf("burler: profile YAML: key \"language-skills\" must be a boolean")
		}
		if err := parsed.LanguageSkills.Decode(&languageSkills); err != nil {
			return burlerengine.Profile{}, fmt.Errorf("burler: profile YAML: key \"language-skills\" must be a boolean: %w", err)
		}
	}

	return burlerengine.Profile{
		Target: burlerengine.FileSet{
			Paths:        parsed.Target.Paths,
			Instructions: parsed.Target.Instructions,
		},
		Fasit: burlerengine.FileSet{
			Paths:        parsed.Fasit.Paths,
			Instructions: parsed.Fasit.Instructions,
		},
		Rubric:            parsed.Rubric,
		FixScope:          burlerengine.FixScope(parsed.FixScope),
		ToolUse:           parsed.ToolUse,
		ClusterFan:        parsed.ClusterFan,
		FixFan:            parsed.FixFan,
		ReviewPath:        parsed.ReviewPath,
		FixerReportPath:   parsed.FixerReportPath,
		PriorReviews:      parsed.PriorReviews,
		PriorFixerReports: parsed.PriorFixerReports,
		LanguageSkills:    languageSkills,
	}, nil
}

// runCmd builds the `run` subcommand.
// It validates --profile by hand rather than with MarkFlagRequired, so the flag error goes through SetExit.
func (c *burlerCLI) runCmd() *cobra.Command {
	var (
		profilePath  string
		reviewModel  string
		reviewEffort string
		fixModel     string
		fixEffort    string
		round        string
		timeout      time.Duration
	)

	cmd := &cobra.Command{
		Use:         "run",
		Short:       "run one review+fix round from a profile YAML file",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole, clihelp.WaitingProcessAnnotation: clihelp.AnnotationEnabled},
		Long: `run reads a profile YAML file describing one review+fix round — what to
review, what to judge it against, and how the round is allowed to write its
fixes — drives the round through the real shuttle substrate, and prints its
result as a single JSON envelope.

The round runs two sessions one after the other. A reviewer (role
burler-review) writes the review file. Once lym has accepted the review,
a fixer (role burler-fix) fixes what the reviewer found. A profile naming a fixer fan runs
the twill fixer, whose forks check its fix before the fixer-report is written.
A review with no
findings spawns no fixer: lym writes the fixer report itself, and the envelope
reports fixSkipped true. A reviewer that did not finish runs no fixer. The
envelope reports each half's identity under review and fix.

Example profile YAML:
  target:
    paths: ["docs/overview.md"]
    instructions: ""
  fasit:
    paths: ["_mill/discussion.md"]
    instructions: ""
  rubric: |
    BLOCKING: the doc contradicts the discussion's pinned decisions.
    MEDIUM: a decision is described but its rationale is missing.
    LOW: wording is unclear but not misleading.
    NIT: minor formatting.
  fix-scope: source
  tool-use: false
  cluster-fan: ""  # naming a fan from lenses.yaml activates cluster review, one fork per fan entry
  fix-fan: ""  # naming a fan from lenses.yaml runs the twill fixer, whose forks check its fix
  language-skills: false  # true loads the hub's language skills after burler's own on both seats
  review-path: _lym/burler/review.md
  fixer-report-path: _lym/burler/fixer-report.md
  prior-reviews: []
  prior-fixer-reports: []

Example invocation:
  lym burler run --profile profile.yaml

--review-model/--review-effort and --fix-model/--fix-effort override each
half's provider model and reasoning effort; empty defers to the provider
default. --timeout overrides the shuttle config's run-timeout; zero defers to
the config default.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()

			// ShouldAbort runs first, as the CLI pattern requires of every RunE and as every sibling verb does.
			// A failing PersistentPreRunE has already written its error envelope and recorded the exit code.
			// Checking --profile first would write a second envelope.
			// That envelope would name a missing flag, but the real failure was the refusal above it.
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}

			// A profile file is read by the caller, so no broker request carries a run of it.
			if tenting.Inside() {
				clihelp.SetExit(cmd.Context(), output.Err(out, shuttleengine.NoBrokerRequest("lym burler run reads a profile file its caller names").Error()))
				return nil
			}

			if profilePath == "" {
				clihelp.SetExit(cmd.Context(), output.Err(out, "burler: --profile is required"))
				return nil
			}

			// The path resolves against the seam's cwd, the same base every other relative flag in this invocation uses.
			// A bare os.ReadFile would resolve against the process cwd instead.
			// Under an in-process driver, one relative flag would then name a different directory than the rest.
			data, err := os.ReadFile(cliwire.ResolveToldDir(c.cwd, profilePath))
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("burler: read --profile: %v", err)))
				return nil
			}

			profile, err := decodeProfile(data)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}

			opts := burlerengine.RunOpts{
				Review: shuttleengine.ModelChoice{Model: reviewModel, Effort: reviewEffort},
				Fix:    shuttleengine.ModelChoice{Model: fixModel, Effort: fixEffort},
				// The command resolves no key, so its reviewer's engine is the shuttle.yaml default.
				ReviewKey: shuttleengine.ModelKey{DefaultEngine: true},
				// The same holds for the fixer, and its fan comes from the profile's own key.
				FixKey:    shuttleengine.ModelKey{DefaultEngine: true},
				FixFanKey: "fix-fan",
				Timeout:   timeout,
				Round:     round,
			}

			// Standalone mode boots its own reed session here, idempotently, because nothing else can.
			// `lym reed up` is hub-only, and without this the round's spawn fails with "no reed session".
			// Nil in hub mode, where the session is the operator's or loom's own to manage.
			if c.reedUp != nil {
				if err := c.reedUp(); err != nil {
					clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("burler: bring up the standalone reed session: %v", err)))
					return nil
				}
			}

			review, err := c.engine.Review(profile, opts)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}

			// A reviewer that did not finish leaves no accepted review for a fixer to act on.
			var fix burlerengine.FixResult
			if review.Outcome == shuttleengine.OutcomeDone {
				fix, err = c.engine.Fix(profile, opts, review.Digest)
				if err != nil {
					clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
					return nil
				}
			}

			clihelp.SetExit(cmd.Context(), output.Ok(out, resultEnvelope(review, fix, c.mode, c.stateDir, c.stencilsDir)))
			return nil
		},
	}

	cmd.Flags().StringVar(&profilePath, "profile", "", "path to the profile YAML file describing this round (required)")
	cmd.Flags().StringVar(&reviewModel, "review-model", "", "the reviewer's provider model override; empty defers to the engine/provider default")
	cmd.Flags().StringVar(&reviewEffort, "review-effort", "", "the reviewer's reasoning-effort override; empty defers to the provider default")
	cmd.Flags().StringVar(&fixModel, "fix-model", "", "the fixer's provider model override; empty defers to the engine/provider default")
	cmd.Flags().StringVar(&fixEffort, "fix-effort", "", "the fixer's reasoning-effort override; empty defers to the provider default")
	cmd.Flags().StringVar(&round, "round", "", "round token used to fill the strand-name template")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "wall-clock deadline before an in-progress run is classified as timed out (0 = config default)")

	return cmd
}

// resultEnvelope builds the JSON envelope the run verb prints from the two halves' results.
// It is a separate function, not an inline map literal, so its shape can be unit-tested without a live engine call.
// fix is the zero FixResult when the review did not finish, so the fixer was never reached.
// The outcome is the fix half's when the fix ran, and the review's otherwise.
// The verdict, fork count and cluster warnings come from the review; fixSkipped reports a fix that spawned no fixer.
// forkCount is zero when review.ForkAudit is nil, which holds for a non-cluster review or one that never reached done.
//
// mode, stateDir and stencilsDir describe how the stack was wired.
// They are passed in rather than read off a receiver.
// They are emitted in both modes: a mode field present only in standalone could not tell the two modes apart.
// stencilsDir is worth reporting in a hub run pointed at an experimental stencil set.
// stateDir is empty in hub mode, where no derived state directory exists.
func resultEnvelope(review burlerengine.ReviewResult, fix burlerengine.FixResult, mode, stateDir, stencilsDir string) map[string]any {
	forkCount := 0
	if review.ForkAudit != nil {
		forkCount = len(review.ForkAudit.Forks)
	}
	outcome := review.Outcome
	if fix.Outcome != "" {
		outcome = fix.Outcome
	}

	return map[string]any{
		"outcome":         string(outcome),
		"verdict":         string(review.Verdict),
		"reviewPath":      review.ReviewPath,
		"fixerReportPath": fix.FixerReportPath,
		"review":          halfEnvelope(review.Review),
		"fix":             halfEnvelope(fix.Fix),
		"fixSkipped":      fix.Skipped,
		"clusterWarnings": review.ClusterWarnings,
		"forkCount":       forkCount,
		"mode":            mode,
		"stateDir":        stateDir,
		"stencilsDir":     stencilsDir,
	}
}

// halfEnvelope maps one half of a round onto its JSON object.
// startError is empty for a half that started.
func halfEnvelope(half burlerengine.Half) map[string]any {
	return map[string]any{
		"sessionId":            half.SessionID,
		"strandGuid":           half.StrandGUID,
		"lastAssistantMessage": half.LastAssistantMessage,
		"runDir":               half.RunDir,
		"startError":           half.StartError,
	}
}
