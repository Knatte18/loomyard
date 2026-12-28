// cli.go builds the `lym rewrite` subtree and its verbs.

// Package rewritecli provides `lym rewrite`, the tools of a rewrite of a repository's comments and doc files.
// `new` files the draft task whose agent coordinates the rewrite.
// In that task's worktree, `divide` divides a round among agents and `check` checks a finished block.
// `check` also formats the block's source files, and only one `check` of the hub formats at a time.
//
// Two more verbs edit files by a fixed rule, in any directory and only when asked for:
// `reflow` puts Markdown prose on one sentence per line, and `swap` replaces one word by another and keeps its case.
package rewritecli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/contracts/specs"
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/languageconfig"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/rewriteengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/sourceformat"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// taskStencil names the stencil the task's body renders from.
const taskStencil = "rewrite-template-task"

// Command returns the `lym rewrite` subtree.
func Command() *cobra.Command {
	rewrite := &cobra.Command{
		Use:   "rewrite",
		Short: "tools of a rewrite of the repository's comments and doc files by agents",
		Long: `rewrite holds the tools of a rewrite of a repository's docstrings, comments and
doc files: new files the task whose agent coordinates it, divide divides one
round of it among agents, and check checks a finished block.

Two verbs edit files by a fixed rule, with no agent and in any directory:
reflow puts Markdown prose on one sentence per line, and swap replaces one word
by another and keeps its case.`,
		RunE: clihelp.GroupRunE,
	}
	rewrite.AddCommand(newCommand(), divideCommand(), checkCommand(), reflowCommand(), swapCommand())
	return rewrite
}

// newCommand returns the verb that files the task.
func newCommand() *cobra.Command {
	var slug string
	cmd := &cobra.Command{
		Use:         "new",
		Short:       "file a draft task that rewrites the repository's comments and docs with the operator",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `new files a sampler task whose agent coordinates a rewrite of the repository's
comments and doc files with the operator. The task is a draft: nothing starts
before it is released. Run it from the anchor of any worktree of the hub.

Example:
  lym rewrite new`,
		Args: cobra.NoArgs,
		RunE: clihelp.WrapRunCtx(func(ctx context.Context, out io.Writer, _ []string) int {
			if err := fileTask(ctx, slug); err != nil {
				return output.Err(out, "rewrite: "+err.Error())
			}
			return output.Ok(out, map[string]any{"slug": slug, "status": boardengine.StatusDraft})
		}),
	}
	cmd.Flags().StringVar(&slug, "slug", "rewrite", "slug of the task, one the board does not hold")
	return cmd
}

// fileTask files the draft task named slug on the board of the hub that ctx's directory lies in.
func fileTask(ctx context.Context, slug string) error {
	location, err := locate(ctx)
	if err != nil {
		return err
	}
	template, err := stencilstore.Read(fabriclayout.StencilsDir(location.HubPath), taskStencil)
	if err != nil {
		return err
	}
	// An empty hub path gives the path as it runs from the hub, which holds on every machine.
	coordinator := filepath.Join(fabriclayout.SpecsDir(""), stencilstore.RelPath(specs.RewriteCoordinatorSpecName))
	body, err := stencil.Fill(template, map[string]string{"coordinator_path": filepath.ToSlash(coordinator)})
	if err != nil {
		return fmt.Errorf("render stencil %q: %w", taskStencil, err)
	}
	config, err := boardengine.HubConfig(location.HubPath)
	if err != nil {
		return err
	}
	config.StrandName = os.Getenv(agentname.StrandNameEnv)
	board := boardengine.New(config)
	if _, taken, err := board.GetTask(slug); err != nil {
		return err
	} else if taken {
		return fmt.Errorf("the board already holds an entry %s; pass another slug with --slug", slug)
	}
	_, err = board.UpsertTask(map[string]any{
		"slug":         slug,
		"title":        "Rewrite the repository's comments and docs",
		"brief":        "Rewrite docstrings, comments and doc files with the operator, by many agents",
		"kind":         boardengine.KindTask,
		"recipe":       shedrun.RecipeSampler,
		"labels":       []string{boardengine.LabelEnhancement},
		"body":         stencil.StripLeadingComment(string(body)),
		"run_settings": map[string]any{"sampler": map[string]any{"code_review": false}},
	})
	return err
}

// divideCommand returns the verb that divides a round.
func divideCommand() *cobra.Command {
	var include, exclude, names, defaults []string
	var model string
	var target int
	var rate float64
	for _, round := range rewriteengine.Rounds {
		names = append(names, round.Name)
		defaults = append(defaults, fmt.Sprintf("  %-6s %-15s %6d tokens  %.2f tokens per byte", round.Name, round.Model, round.Target, round.Rate))
	}
	divideCmd := &cobra.Command{
		Use:         "divide <round>",
		Short:       "divide one round of a rewrite into blocks for workers and areas for leads",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: fmt.Sprintf(`divide packs the files of a round into blocks, one per worker, and neighbouring
blocks into areas, one per lead. It stores the plan in the worktree, in place
of the round's earlier one, and prints its path and each block with the
prompt, model and effort of its worker. The prompt is short and names the
prompt_file, which holds the full one. It changes no file of the repository.

short takes comment blocks of at most 5 lines, long the longer ones and missing
docstrings, doc the doc files. Generated files are left out. A block's context
is reckoned as %d tokens plus a rate for each byte of its files. The rate is the
highest that check measured in this worktree for the round on the same model
and effort, leaving out blocks whose peak was mostly the start cost, and the
round's default when none was measured. The default model, context target and
rate of each round:

%s

A block of short or long gets a reviewer after its worker: its review holds the
reviewer's model, effort, prompt and prompt_file, and the file its diff is
written to.

A source file over %d bytes is a large file. It gets a block of its own,
large_file, for one worker on %s that takes the text of short and long in one
pass, with no reviewer, and the other round then leaves the file out. Its block's
tokens follow a fixed rate.

With --model naming another model than the round's default, the reviewers run on
that model too, and a large file runs as any other. The default target and rate
fit the default model alone, so pass --target, and --rate until check has
measured a block on the other model.

Example:
  lym rewrite divide short --include internal --exclude internal/legacy`,
			rewriteengine.StartTokens, strings.Join(defaults, "\n"), rewriteengine.LargeFileBytes, rewriteengine.Rounds[0].LargeFileModel),
		Args: cobra.ExactArgs(1),
		RunE: clihelp.WrapRunCtx(func(ctx context.Context, out io.Writer, args []string) int {
			round, ok := rewriteengine.RoundNamed(args[0])
			if !ok {
				return output.Err(out, fmt.Sprintf("rewrite: %q is no round; name one of %s", args[0], strings.Join(names, ", ")))
			}
			round.Target = cmp.Or(target, round.Target)
			if round.Target <= rewriteengine.StartTokens || rate < 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
				return output.Err(out, fmt.Sprintf("rewrite: --target must be above %d and --rate must be a finite number not below 0", rewriteengine.StartTokens))
			}
			divided, err := divide(ctx, round, model, rate, include, exclude)
			if err != nil {
				return output.Err(out, "rewrite: "+err.Error())
			}
			return output.Ok(out, map[string]any{
				"round": divided.plan.Round, "plan": divided.path, "engine": divided.plan.Engine, "areas": divided.plan.Areas,
				"rate": divided.rate, "rate_from": divided.rateFrom,
			})
		}),
	}
	flags := divideCmd.Flags()
	flags.StringArrayVar(&include, "include", nil, "file or directory to take, from the worktree's root; repeatable; none takes all")
	flags.StringArrayVar(&exclude, "exclude", nil, "file or directory to leave out, from the worktree's root; repeatable")
	flags.StringVar(&model, "model", "", "model spec of the workers with an effort, <alias>[<effort>]; empty takes the round's default")
	flags.IntVar(&target, "target", 0, "context in tokens a block is packed to; 0 takes the round's default")
	flags.Float64Var(&rate, "rate", 0, "context tokens a worker spends per byte of its files; 0 takes the measured rate, or the round's default")
	return divideCmd
}

// division is a stored plan and the rate its blocks were sized by.
type division struct {
	plan rewriteengine.Plan
	// path is the file that holds the plan.
	path string
	rate float64
	// rateFrom says where the rate came from.
	rateFrom string
}

// divide divides round over the paths included and not excluded in the worktree of ctx's directory.
// An empty model stands for the round's default.
// A rate of zero stands for the one the worktree's measurements give, or the round's default without any.
func divide(ctx context.Context, round rewriteengine.Round, model string, rate float64, include, exclude []string) (none division, err error) {
	location, err := locate(ctx)
	if err != nil {
		return none, err
	}
	dirs := fabricengine.ConfigDirs(location)
	settings, err := agentSettings(dirs, round, model)
	if err != nil {
		return none, err
	}
	rateFrom := "--rate"
	if rate == 0 {
		rate, rateFrom, err = measuredRate(location.AnchorPath(), round, settings.Choice)
		if err != nil {
			return none, err
		}
	}
	settings.Round.Rate = rate
	skills := []string{"scribe:prose"}
	if !round.Docs {
		language, err := languageconfig.Load(dirs)
		if err != nil {
			return none, err
		}
		skills = append(append(skills, "scribe:code-quality"), language.Skills...)
	}
	tracked, err := gitrepo.New(location.WorktreePath()).Files(gitrepo.FileQuery{Tracked: true})
	if err != nil {
		return none, err
	}
	largeFiles, err := rewriteengine.ReadLargeFiles(location.AnchorPath())
	if err != nil {
		return none, err
	}
	files, err := rewriteengine.SelectFiles(location.WorktreePath(), tracked, settings.Round, include, exclude, largeFiles)
	if err != nil {
		return none, err
	}
	if len(files) == 0 {
		return none, fmt.Errorf("no tracked file under the paths given holds text of the round %s that no other round took with a large file", round.Name)
	}
	settings.Skills, settings.Now = skills, time.Now().UTC()
	settings.Worktree, settings.Anchor = location.WorktreePath(), location.AnchorPath()
	settings.StencilsDir = fabriclayout.StencilsDir(location.HubPath)
	plan, err := rewriteengine.Divide(files, settings)
	if err != nil {
		return none, err
	}
	if err := rewriteengine.WritePlan(location.AnchorPath(), plan, include, exclude); err != nil {
		return none, err
	}
	path := rewriteengine.PlanPath(location.AnchorPath(), round.Name)
	return division{plan: plan, path: path, rate: rate, rateFrom: rateFrom}, nil
}

// measuredRate returns the rate the measurements of the worktree anchored at anchor give for the round on choice,
// or the round's default when none counts, and where the rate came from.
func measuredRate(anchor string, round rewriteengine.Round, choice shuttleengine.ModelChoice) (float64, string, error) {
	measurements, err := rewriteengine.ReadMeasurements(anchor)
	if err != nil {
		return 0, "", err
	}
	rate, blocks := rewriteengine.MeasuredRate(measurements, round, choice)
	of := fmt.Sprintf("of the round %s on %s[%s]", round.Name, choice.Model, choice.Effort)
	if blocks == 0 {
		return rate, "the default: no measured block " + of + " is large enough to go by", nil
	}
	return rate, fmt.Sprintf("the highest of the measured blocks %s, %d in number", of, blocks), nil
}

// agentSettings returns the settings that say how the round's agents run,
// with its workers on the model spec workerModel, empty for the round's default.
// With workers on another model than the default, the reviewers run on it too and a large file is taken as any other.
func agentSettings(dirs configengine.Dirs, round rewriteengine.Round, workerModel string) (none rewriteengine.Settings, err error) {
	usual, err := agentChoice(dirs, round.Model)
	if err != nil {
		return none, err
	}
	settings := rewriteengine.Settings{Round: round, Choice: usual}
	if workerModel != "" {
		if settings.Choice, err = agentChoice(dirs, workerModel); err != nil {
			return none, err
		}
	}
	if settings.Choice.Model != usual.Model {
		settings.Round.LargeFileModel = ""
		settings.Reviewer = settings.Choice
		return settings, nil
	}
	if spec := settings.Round.LargeFileModel; spec != "" {
		if settings.LargeFile, err = agentChoice(dirs, spec); err != nil {
			return none, err
		}
	}
	if spec := settings.Round.ReviewerModel; spec != "" {
		if settings.Reviewer, err = agentChoice(dirs, spec); err != nil {
			return none, err
		}
	}
	return settings, nil
}

// agentChoice resolves the model spec of a block's agent.
func agentChoice(dirs configengine.Dirs, spec string) (none shuttleengine.ModelChoice, err error) {
	parsed, err := modelspec.Parse(spec)
	if err != nil {
		return none, err
	}
	registry, err := modelspec.LoadRegistry(dirs)
	if err != nil {
		return none, err
	}
	resolved, err := registry.Resolve(parsed)
	if err != nil {
		return none, err
	}
	choice := shuttleengine.NewModelChoice(resolved)
	if choice.Effort == "" || choice.Version != "" {
		return none, fmt.Errorf("the model spec %q must name an effort and no version, such as sonnet[medium]", spec)
	}
	if shuttleengines.RecordReaders(dirs)[choice.Engine].Transcripts == nil {
		return none, fmt.Errorf("lym reads no transcripts of the engine %q, so no block could be checked; name a model of another engine", choice.Engine)
	}
	return choice, nil
}

// checkCommand returns the verb that checks a finished block.
func checkCommand() *cobra.Command {
	return &cobra.Command{
		Use:         "check <block>",
		Short:       "check one finished block of a rewrite and format its source files",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: `check prints the peak context of a block's worker in tokens, and whether the
block passes or each reason it fails:
  - no reviewer of a block that gets one started after its worker
  - a message of the worker or the reviewer ran on another model or effort
  - one of them did not load a skill before its first edit
  - one of them did not read its full prompt or a file of the block, or the
    reviewer not the diff
  - more than comments and docstrings changed in a source file since HEAD
A directive comment, such as //go:build or # noqa, counts as code.
The comment directly above import "C" in a Go file does too.

Layout fails no block: check formats each source file of the block in which only
comments and docstrings changed, with its language's formatter, unless the hub
has formatting turned off. A note in notes names what was left unformatted: a
file, or the language when its formatter is missing or failed. A language the
repository declares no formatter for gets no note. One check of the hub formats
at a time and the others wait; a note says when the wait ended too early or the
lock could not be taken, and that no file was formatted.

The peak of a block that passes is stored in the worktree, in place of the
block's earlier one, and divide takes its rate from the stored peaks.

Example:
  lym rewrite check short-001`,
		Args: cobra.ExactArgs(1),
		RunE: clihelp.WrapRunCtx(func(ctx context.Context, out io.Writer, args []string) int {
			verdict, err := check(ctx, args[0])
			if err != nil {
				return output.Err(out, "rewrite: "+err.Error())
			}
			fields := map[string]any{"block": args[0], "peak_context": verdict.PeakContext}
			if len(verdict.Notes) > 0 {
				fields["notes"] = verdict.Notes
			}
			if len(verdict.Reasons) > 0 {
				fields["reasons"] = verdict.Reasons
				return output.ErrFields(out, fmt.Sprintf("rewrite: the block %s fails its check", args[0]), fields)
			}
			return output.Ok(out, fields)
		}),
	}
}

// check checks the block of that name in the worktree of ctx's directory and formats its source files.
// It stores the peak of a block that passes.
func check(ctx context.Context, name string) (rewriteengine.Verdict, error) {
	location, err := locate(ctx)
	if err != nil {
		return rewriteengine.Verdict{}, err
	}
	plan, block, err := rewriteengine.ReadBlock(location.AnchorPath(), name)
	if err != nil {
		return rewriteengine.Verdict{}, err
	}
	dirs := fabricengine.ConfigDirs(location)
	format, err := formatterOf(ctx, dirs, location)
	if err != nil {
		return rewriteengine.Verdict{}, err
	}
	repo := gitrepo.New(location.WorktreePath())
	verdict, err := rewriteengine.Check(plan, block, rewriteengine.Sources{
		Worktree:    location.WorktreePath(),
		SessionDir:  location.AnchorPath(),
		Transcripts: shuttleengines.RecordReaders(dirs)[plan.Engine].Transcripts,
		Committed:   func(file string) ([]byte, bool, error) { return repo.FileAt("HEAD", file) },
		Format:      format,
	})
	if err != nil || len(verdict.Reasons) > 0 || verdict.PeakContext == 0 {
		return verdict, err
	}
	return verdict, rewriteengine.StorePeak(location.AnchorPath(), plan, block, verdict.PeakContext)
}

// formatterOf returns the function that formats files of location's worktree in place and notes what it left.
// A fixture under a `testdata` directory gets a note of its own.
// The function waits while another process of the hub formats a block.
// When it gets no turn, it formats nothing and a note says why.
// It does nothing on a hub whose gate config turns formatting off.
func formatterOf(ctx context.Context, dirs configengine.Dirs, location *lymcwd.Location) (func(files []string) []string, error) {
	config, err := gateslot.LoadConfig(dirs)
	absent := errors.Is(err, gateslot.ErrConfigAbsent)
	if err != nil && !absent {
		return nil, err
	}
	if !absent && !config.Format {
		return func([]string) []string { return nil }, nil
	}
	return func(files []string) []string {
		turn, err := waitForFormatTurn(ctx, dirs, location.HubPath)
		if errors.Is(err, context.DeadlineExceeded) {
			return []string{fmt.Sprintf("no file was formatted, so run this check again: the wait for the other blocks' formatting ended: %v", err)}
		}
		if err != nil {
			return []string{fmt.Sprintf("no file was formatted: the lock of the block formatting could not be taken: %v", err)}
		}
		defer func() {
			if err := turn.Release(); err != nil {
				logger.Warn("rewrite check: could not release the lock of the block formatting", "cause", err)
			}
		}()
		request := sourceformat.Request{Root: location.WorktreePath(), Files: files, Languages: langtable.Shipped()}
		notes := sourceformat.Format(ctx, request).Notes
		for _, file := range files {
			if sourceformat.UnderTestdata(file) {
				notes = append(notes, file+" is a fixture no formatter rewrites, so set right by hand only the lines the rewrite changed")
			}
		}
		return notes
	}, nil
}

// waitForFormatTurn returns the held lock that lets this process alone format a block in the hub at hubPath.
// It waits at most the keep-warm cap of the calling agent's role; the caller releases the lock.
func waitForFormatTurn(ctx context.Context, dirs configengine.Dirs, hubPath string) (*lock.FileLock, error) {
	path := fabriclayout.RewriteFormatLockPath(hubPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	// A cap of zero means the engine keeps no session warm, so nothing bounds the wait.
	keepWarm := shuttleengines.KeepWarm(dirs, os.Getenv(agentname.StrandNameEnv))
	if keepWarm.Fallback != nil {
		logger.Debug("rewrite check: the wait for the formatting takes the fallback keep-warm cap", "cap", keepWarm.Cap, "cause", keepWarm.Fallback)
	}
	if keepWarm.Cap > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, keepWarm.Cap)
		defer cancel()
	}
	return lock.AcquireWriteLockContext(ctx, path)
}

// locate resolves the worktree that ctx's directory lies in.
func locate(ctx context.Context) (*lymcwd.Location, error) {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return nil, err
	}
	return lymcwd.Resolve(cwd)
}
