// cli.go builds the board module's cobra command tree over one store, board.json, whose entries carry a kind and labels.
// Config is the Bolt checkout's _lym/config/board.yaml and the data dir is the hub's, whatever worktree a verb runs in;
// the hidden --board-path flag names the data dir instead, with no config or path resolution.

package boardcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubboard"
	"github.com/Knatte18/loomyard/internal/hubissues"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/spf13/cobra"
)

// Command returns the cobra command tree for the board module.
func Command() *cobra.Command {
	// b is nil until PersistentPreRunE runs.
	var b *boardengine.Board
	board := func() *boardengine.Board { return b }
	// config is the Config PersistentPreRunE loaded.
	var config boardengine.Config
	// profiles loads the hub's run profiles from the board dir PersistentPreRunE resolved.
	profiles := func() (runprofile.Profiles, error) {
		return runprofile.Load(configengine.Dirs{Board: config.Path})
	}
	// location is the worktree PersistentPreRunE resolved, nil under --board-path.
	var location *lymcwd.Location
	// hubRepo opens the hub's own repository's issues, resolved only on demand.
	hubRepo := func() (*hubissues.Repo, error) {
		if location == nil {
			return nil, fmt.Errorf("intake needs the hub's repository, which only a run from a hub worktree resolves: run it from a worktree of the hub")
		}
		url, err := fabricengine.HubRepoURL(location)
		if err != nil {
			return nil, err
		}
		return hubissues.Open(url, config.IntakeTrustedLogins...)
	}
	// intakePlaces places the intake agent's files under the prime, resolved only on demand.
	intakePlaces := func() (intakeGeometry, error) {
		if location == nil {
			return intakeGeometry{}, fmt.Errorf("the intake record is resolved only from a hub worktree, not under --board-path: run the verb from a worktree of the hub")
		}
		return resolveIntakeGeometry(location)
	}
	// recordsBranchLive reports whether a slug's records branch is live, by the test a raddle start adopts the branch by.
	// Origin is skipped under the fabric skip environment.
	// That environment is a test and CI bypass, so this answer and a raddle start agree on origin only outside it.
	recordsBranchLive := func(slug string) (bool, error) {
		if location == nil {
			return false, fmt.Errorf("the records branch is resolved only from a hub worktree, not under --board-path: run the verb from a worktree of the hub")
		}
		fabricConfig, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(location))
		if err != nil {
			return false, err
		}
		skip := fabricengine.EnvSyncOptions()
		return fabricengine.NewTopology(fabricConfig).RecordsBranchLive(location, slug, fabricengine.AddOptions{SkipGit: skip.SkipGit, SkipPush: skip.SkipPush})
	}
	// checks is what an entry's run_settings, profile and account are judged against.
	// Its account check reads the hub's letters and the registered accounts.
	// Under --board-path no worktree resolves, so it checks nothing there.
	checks := entrySettingsChecks{
		profiles: profiles,
		accountValue: func(value string, requireRegistered bool) error {
			if location == nil {
				return nil
			}
			keeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(location), shuttleengine.Worktree{})
			if !ok {
				return nil
			}
			return keeper.CheckAccountValue(value, requireRegistered)
		},
	}

	cmd := &cobra.Command{
		Use:   "board",
		Short: "read and write the task-tracker board's tasks and notes",
		// The dash keeps the legend from reading as a continuation of the Short it follows on the index line.
		Annotations: map[string]string{
			clihelp.IndexNoteAnnotation:         "— " + payloadLegend,
			clihelp.IndexNoteAudienceAnnotation: clihelp.AudienceOperator,
		},
		Long: `board manages the task-tracker board for the current lym worktree.

The board is one store: every entry is a task, a note, a project or an action (its kind). Only a task can be
claimed; a note is an idea or observation; an action runs one configured script in the prime. A project groups
entries: a task or note joins it through its "project" field, the project lists its members' plan
order in "order", and its "beam" flag, set only by "lym beam create", makes it
a long-lived pair that runs its members. "get" and "list" carry an entry's "parent_beam", the slug of
the beam above it, "root" when the prime is its parent. A task carries at least
one type label, a note exactly one, and every label must be configured in board.yaml. Every entry
carries a handle the board assigns, T and a number for a task, P and a number for a project, A and a number for an action, a
note's type letter and a number for a note, such as T4 or B2. The README renders tasks split into dependency layers and notes grouped by
type, each table sorted by handle. Agents read and write the
board through "lym board", never through the JSON files under ` + fabriclayout.BoltDirName + `.

The config file is the hub's <hub>/` + fabriclayout.BoltDirName + `/_lym/config/board.yaml, read whatever worktree the verb runs in.
It controls non-geometry settings: the ` + boardKeyName("readme") + `
and ` + boardKeyName("design_prefix") + ` filenames and the ` + boardKeyName("types") + ` and ` + boardKeyName("labels") + ` lists. The board data dir (<hub>/` + fabriclayout.BoltDirName + `) is
derived from the worktree layout and is not config- or env-overridable.
Running "lym board" with no subcommand lists available subcommands without
requiring a git repo.

` + payloadLegend,
	}

	boardPathFlag := cmd.PersistentFlags().String("board-path", "", "internal: the absolute board dir to use, with no config or path resolution")
	if err := cmd.PersistentFlags().MarkHidden("board-path"); err != nil {
		panic(fmt.Sprintf("board: MarkHidden board-path: %v", err))
	}

	cmd.RunE = clihelp.GroupRunE

	cmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		if cmd.Name() == "board" || cmd.Name() == "intake" || cmd.Name() == "triage" || cmd.Name() == "policy" || cmd.Name() == depsGroup {
			return nil
		}

		ctx := cmd.Context()
		var cfg boardengine.Config

		// --board-path names the board dir itself, so config and path resolution are skipped.
		if *boardPathFlag != "" {
			cfg = boardengine.ApplySkipEnv(boardengine.Config{Path: *boardPathFlag})
			hubboard.SetSessionSeams(&cfg, nil)
		} else {
			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				output.Err(cmd.OutOrStdout(), fmt.Sprintf("failed to get working directory: %v", err))
				clihelp.Abort(ctx, 1)
				return nil
			}

			layout, rerr := lymcwd.Resolve(cwd)
			if rerr != nil {
				output.Err(cmd.OutOrStdout(), rerr.Error())
				clihelp.Abort(ctx, 1)
				return nil
			}
			location = layout

			cfg, err = hubboard.SessionConfig(layout)
			if err != nil {
				output.Err(cmd.OutOrStdout(), err.Error())
				clihelp.Abort(ctx, 1)
				return nil
			}
		}

		config = cfg
		b = boardengine.New(cfg)
		return nil
	}

	var promoteRecipe, promoteAccount string
	promoteCmd := &cobra.Command{
		Use:         "promote {slug|id|handle, depends_on?, why?}",
		Short:       "turn a note into a task once it is ready to be claimed",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to move an idea or observation on the board into work that a run can take on.

A task is returned unchanged, and nothing is written.
The promoted entry drops the note's priority and handle, and takes the lowest free T handle.
--account is judged as an upsert's "account" is; without it the task keeps the note's own.
The task keeps the note's own depends_on, and a "depends_on" in the payload replaces it.
A Sketch, or any discussed note whose decision record is stored, becomes a task only with recipe
raddle, which keeps its record and releases the task so its raddle run starts: a promote with no
--recipe gives it raddle, --recipe raddle is accepted, and any other recipe is refused.
Such a task takes no depends_on, since its run only splits the record and reads the board as it
stands: a promote that leaves it one is refused, and the parts the run files carry the waits.
On an entry that is already a task, a "depends_on" other than its own is refused; change it with
"lym board set-deps". An --account other than its own is refused too; change it with "lym board upsert".
The "notice" names siblings sharing a new depends_on and paths, or labels where touches are missing; a "warning" names steps left to the operator or orch.
Demotion goes through "lym board upsert" with "kind":"note".

Fields:
  "slug"       string  — entry slug (one of slug, id or handle)
  "id"         integer — entry id (one of slug, id or handle)
  "handle"     string  — entry handle, such as B4 (one of slug, id or handle)
  "depends_on" array   — dependency slugs the promoted task waits on, replacing the note's own (optional); a Sketch takes none

Examples:
  lym board promote '{"slug":"my-note"}'
  lym board promote B4
  lym board promote S3
  lym board promote '{"handle":"B4","depends_on":["other-task"]}'` + slugLimitNote(),
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			if len(args) == 0 {
				return outputError(out, "json payload required")
			}
			lookup, m, err := resolveLookup([]byte(args[0]), promotePayload)
			if err != nil {
				return outputError(out, err.Error())
			}
			why, err := takeWhy(m)
			if err != nil {
				return outputError(out, err.Error())
			}
			var dependsOn []string
			if value, given := m["depends_on"]; given {
				if dependsOn, err = dependsOnList(value); err != nil {
					return outputError(out, err.Error())
				}
			}
			account, accountNotice := "", ""
			if promoteAccount != "" {
				current, found, err := b.GetTask(lookup)
				if err != nil {
					return outputError(out, err.Error())
				}
				if !found {
					return outputError(out, fmt.Sprintf("task not found: %v", lookup))
				}
				fields := map[string]any{"slug": current.Slug, "account": promoteAccount}
				if accountNotice, err = prepareEntrySettings(b, fields, strandNameFromEnv(), checks); err != nil {
					return outputError(out, err.Error())
				}
				account, _ = fields["account"].(string)
			}
			result, err := b.WithWhy(why).PromoteTo(lookup, promoteRecipe, account, dependsOn)
			if err != nil {
				return outputError(out, err.Error())
			}
			return outputOkWithNoticeAndWarning(out, map[string]any{"task": result.Task},
				joinNotices(accountNotice, siblingNotice(result.Siblings)), joinNotices(result.RecordWarning, result.StepsWarning, result.RenderWarning))
		}),
	}
	promoteCmd.Flags().StringVar(&promoteRecipe, "recipe", "", "set the promoted task's recipe in the same write; a Sketch takes raddle when none is given, and no other")
	promoteCmd.Flags().StringVar(&promoteAccount, "account", "", `set the promoted task's Claude account in the same write: "auto" or a letter of claude.account_letters`)

	renameCmd := &cobra.Command{
		Use:         "rename {slug|id|handle, to, why?}",
		Short:       "change an entry's slug in one write, keeping every other field and rewriting depends_on",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to give an entry a better name without filing it anew or losing the waits on it.
The write is atomic: the entry keeps its id and every other field, no revised date changes,
and every other entry's depends_on names the new slug.
Refused, with nothing written, for an absent entry, an entry held by a run, and a target that is
empty, too long or already an entry's slug.
Body and brief text is never rewritten: "mentions" lists the entries whose body or brief still name
the old slug as a whole word, the renamed entry included, to fix by hand, and is [] when none does.
A discussed entry's decision record file moves with it. When that step fails after the write, the entry
is renamed and the verb reports the error beside "task" and "mentions": "rename moved the entry but not its decision record" names the
record file left at the old slug's name, which the entry's next Discussion approval stores again under the
new slug; "rename saved the entry, but the orphaned decision record ... could not be removed" names the file
at the new slug's name, to remove by hand.

Fields:
  "slug"   string  — current slug (one of slug, id or handle)
  "id"     integer — numeric entry ID (one of slug, id or handle)
  "handle" string  — entry handle, such as B4 (one of slug, id or handle)
  "to"     string  — the new slug (required)

Output:
  {"ok":true,"task":{...},"mentions":["other-entry"]}

Example:
  lym board rename '{"slug":"old-name","to":"new-name"}'` + slugLimitNote(),
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			if len(args) == 0 {
				return outputError(out, "json payload required")
			}
			selector, m, err := resolveLookup([]byte(args[0]), renamePayload)
			if err != nil {
				return outputError(out, err.Error())
			}
			to, ok := m["to"].(string)
			if !ok {
				return outputError(out, "to must be a string")
			}
			why, err := takeWhy(m)
			if err != nil {
				return outputError(out, err.Error())
			}
			result, err := b.WithWhy(why).Rename(selector, to)
			var recordErr *boardengine.DecisionRecordError
			if errors.As(err, &recordErr) {
				fields := map[string]any{"task": result.Task, "mentions": result.Mentions}
				if result.RenderWarning != "" {
					fields["warning"] = result.RenderWarning
				}
				return output.ErrFields(out, err.Error(), fields)
			}
			if err != nil {
				return outputError(out, err.Error())
			}
			return outputOkWithNoticeAndWarning(out, map[string]any{"task": result.Task, "mentions": result.Mentions}, "", result.RenderWarning)
		}),
	}

	var pruneApply bool
	pruneCmd := &cobra.Command{
		Use:         "prune",
		Short:       "remove the done tasks, clearing finished work off the board",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to clear finished work off the board, after seeing what would go.
Without --apply it is a dry run: it prints the slugs it would remove and changes nothing.
With --apply it removes the done entries, strips their slugs from other depends_on, and prints them under "removed". A done project that a kept entry names stays, and a done action stays 7 days after it settled.
It also removes, as "raddle_stores", the store of each Sketch that is off the board with all it filed. "applied" is true or false.

Example:
  lym board prune
  lym board prune --apply`,
		Args: cobra.NoArgs,
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			pruned, err := b.Prune(pruneApply)
			if err != nil {
				return outputError(out, err.Error())
			}
			if pruned.Removed == nil {
				pruned.Removed = []string{}
			}
			return outputOkWithNoticeAndWarning(out, map[string]any{"removed": pruned.Removed, "raddle_stores": pruned.RaddleStores, "applied": pruneApply},
				"", pruned.RenderWarning)
		}),
	}
	pruneCmd.Flags().BoolVar(&pruneApply, "apply", false, "remove the done tasks (default is dry-run/report)")

	var findText bool
	var findLabels []string
	findCmd := &cobra.Command{
		Use:         "find <text>...",
		Short:       "find tasks whose slug, title, brief or body contains the text",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to see whether work or an idea is on the board already, or to find a forgotten slug.

Done tasks are searched too, and the arguments are joined with single spaces into one search text.
Prints the same tasks array as "lym board list", in an envelope without prime_owner; with --text it prints the compact
listing instead (errors stay JSON); its columns are handle, kind, priority, age, time since last revision, slug, title, labels and, when set, [status].
A --label that is in neither ` + boardKeyName("types") + ` nor ` + boardKeyName("labels") + ` and that no entry carries is refused.

Examples:
  lym board find retry backoff
  lym board find --text retry
  lym board find --label bug retry`,
		Args: cobra.MinimumNArgs(1),
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			tasks, err := b.Find(strings.Join(args, " "), findLabels)
			if err != nil {
				return outputError(out, err.Error())
			}
			return writeListing(out, tasks, findText)
		}),
	}
	findCmd.Flags().BoolVar(&findText, "text", false, "print the compact one-line-per-task listing instead of JSON")
	findCmd.Flags().StringArrayVar(&findLabels, "label", nil, "keep only entries carrying this label; repeatable, all must match")

	raddleCmd := &cobra.Command{
		Use:         "raddle <slug>",
		Short:       "print the approved raddle proposal that filed a Sketch or one of its entries",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to see how a Sketch was split into entries, also after the Sketch has left the board.
Prints its raddle run's approved proposal.yaml, verbatim, with no envelope; the slug is the Sketch's or any its run filed.
It works until prune has removed the Sketch and all it filed, and on another machine once its board pulled the store.
An error for a slug the store does not hold: "lym report raddle" lists the stored Sketches and the removed ones the board's history still shows.

Example:
  lym board raddle my-sketch`,
		Args: cobra.ExactArgs(1),
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			proposal, found, err := b.RaddleProposal(args[0])
			if err != nil {
				return outputError(out, err.Error())
			}
			if !found {
				return outputError(out, fmt.Sprintf("the raddle store holds no Sketch or filed entry %q: `lym report raddle` lists the stored Sketches and the removed ones the board's history still shows", args[0]))
			}
			if _, err := out.Write(proposal); err != nil {
				return outputError(out, err.Error())
			}
			return 0
		}),
	}

	rerenderCmd := &cobra.Command{
		Use:         "rerender",
		Short:       "rebuild the board's rendered files from board.json",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long:        `Can be used to bring the board's rendered files up to date when a change has not reached them.`,
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			return runRerender(out, b)
		}),
	}

	syncCmd := &cobra.Command{
		Use:         "sync",
		Short:       "commit and push pending board changes to the remote",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long:        `Can be used to get board changes held only on this machine to the remote, as after a failed push.`,
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			if err := b.Sync(); err != nil {
				return outputError(out, err.Error())
			}
			return outputSuccess(out)
		}),
	}

	queueCmd := &cobra.Command{
		Use:         "queue {slug|id|handle, before|after|to, why?}",
		Short:       "move a released task to another place in the queue its worktree starts tasks in",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to have urgent work start ahead of other released tasks, or less urgent work wait.

A released task is one with no status; its queue is its parent's.
A parent's dobby starts its released tasks in queue order: its front task first, then the oldest release first. A fast-lane project with no run going has its ready tasks start ahead of the rest, after an open front task and never past the cap on runs.
"lym board list" shows each released task's place as "queue", counted within its parent_beam.
A task a dependency, an owner or a hold keeps waiting keeps its place, and starts ahead of later releases once nothing holds it.
The move changes no entry's scope or dates, and a move that changes nothing writes nothing.
Refused for an entry that is not released, a front task, an anchor outside the task's queue,
and every agent session but the orch's: only the operator orders the queue, or the orch: on the operator's word, or where the autonomy table gives it the move.

Fields:
  "slug"   string        — task slug (one of slug, id or handle)
  "id"     integer       — numeric task ID (one of slug, id or handle)
  "handle" string        — task handle, such as T4 (one of slug, id or handle)
  "before" string|number — the task to stand before, by slug, handle or id (one of before, after or to)
  "after"  string|number — the task to stand after, by slug, handle or id (one of before, after or to)
  "to"     string        — "first" or "last" (one of before, after or to)

Output:
  {"ok":true,"queue":[{"position":1,"handle":"T4","slug":"my-task"}]}

Examples:
  lym board queue '{"slug":"my-task","to":"first"}'
  lym board queue '{"handle":"T7","before":"T4"}'` + slugLimitNote(),
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			if len(args) == 0 {
				return outputError(out, "json payload required")
			}
			selector, m, err := resolveLookup([]byte(args[0]), queuePayload)
			if err != nil {
				return outputError(out, err.Error())
			}
			place, err := queuePlace(m)
			if err != nil {
				return outputError(out, err.Error())
			}
			why, err := takeWhy(m)
			if err != nil {
				return outputError(out, err.Error())
			}
			queue, renderWarning, err := b.WithWhy(why).MoveInQueue(selector, place)
			if err != nil {
				return outputError(out, err.Error())
			}
			return outputOkWithNoticeAndWarning(out, map[string]any{"queue": queue}, "", renderWarning)
		}),
	}

	// accountCells reads the listing's account column from the worktree PersistentPreRunE resolved.
	// Under --board-path no worktree resolves, so the listing has no account column there.
	accountCells := func(listed []boardengine.BriefTask) map[string]string {
		if location == nil {
			return nil
		}
		return listedAccountCells(location, listed)
	}
	cmd.AddCommand(append(storeVerbs(board, checks, recordsBranchLive, accountCells), goalCommands(board)...)...)
	cmd.AddCommand(pickListCommands(&config, profiles, func() *lymcwd.Location { return location })...)
	cmd.AddCommand(
		promoteCmd,
		queueCmd,
		raddleCmd,
		renameCmd,
		pruneCmd,
		findCmd,
		rerenderCmd,
		syncCmd,
		withIntakeRules(intakeCommand(board, hubRepo, intakePlaces), func() *lymcwd.Location { return location }),
		triageCommand(&location), releaseOffersCommand(board, &config, &location),
		openCommand(func() *lymcwd.Location { return location }), depsCommand(board),
	)

	return cmd
}

// slugLimitNote returns the help paragraph that states the longest a slug may be.
func slugLimitNote() string {
	return fmt.Sprintf("\n\nA slug is at most %d characters.", boardengine.MaxSlugLength)
}

// The ends of a release queue that a queue payload's "to" names.
const (
	queueFirst = "first"
	queueLast  = "last"
)

// queuePlace reads where the queue payload m puts its task.
// "before" and "after" name the anchor by slug, handle or numeric id, and "to" names an end, first or last.
// m must hold exactly one of before, after or to.
func queuePlace(m map[string]any) (boardengine.QueuePlace, error) {
	given := 0
	for _, key := range queuePlaceKeys {
		if _, ok := m[key]; ok {
			given++
		}
	}
	if given != 1 {
		return boardengine.QueuePlace{}, fmt.Errorf("exactly one of before, after or to is required")
	}
	if to, ok := m["to"]; ok {
		switch to {
		case queueFirst:
			return boardengine.QueuePlace{}, nil
		case queueLast:
			return boardengine.QueuePlace{After: true}, nil
		}
		return boardengine.QueuePlace{}, fmt.Errorf("to must be %q or %q", queueFirst, queueLast)
	}
	key, after := "before", false
	if _, ok := m["after"]; ok {
		key, after = "after", true
	}
	anchor, err := anchorSelector(key, m[key])
	if err != nil {
		return boardengine.QueuePlace{}, err
	}
	return boardengine.QueuePlace{Anchor: anchor, After: after}, nil
}

// anchorSelector reads the value of the payload key key as an entry selector:
// a handle such as T4, any other string as a slug, or an integral number as an id.
func anchorSelector(key string, value any) (any, error) {
	switch v := value.(type) {
	case string:
		if v == "" {
			break
		}
		if _, _, ok := boardengine.ParseHandle(v); ok {
			return boardengine.Handle(v), nil
		}
		return v, nil
	case float64:
		if v == math.Trunc(v) {
			return v, nil
		}
	}
	return nil, fmt.Errorf("%s must be a slug, a handle such as T4, or an integer id", key)
}

// dependsOnList reads a payload's depends_on value as a list of slugs; a null value reads as an empty list.
func dependsOnList(value any) ([]string, error) {
	if value == nil {
		return []string{}, nil
	}
	arr, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("depends_on must be an array")
	}
	dependsOn := make([]string, 0, len(arr))
	for _, v := range arr {
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("depends_on elements must be strings")
		}
		dependsOn = append(dependsOn, s)
	}
	return dependsOn, nil
}

// storeVerbs builds the store verbs over the one store board returns.
// The upsert paths judge a task's run_settings, profile and account against checks.
// upsert --record-file asks recordsBranchLive whether the entry's records branch is live before it writes.
// list --text asks accountCells for the account cell of each listed entry by slug, and shows none when it returns nil.
func storeVerbs(board func() *boardengine.Board, checks entrySettingsChecks, recordsBranchLive func(slug string) (bool, error),
	accountCells func(listed []boardengine.BriefTask) map[string]string) []*cobra.Command {
	var bodyFile, recordFile string
	upsertCmd := &cobra.Command{
		Use:         "upsert {slug, title?, brief?, body?, depends_on?, touches?, isolated?, status?, kind?, labels?, recipe?, priority?, short_name?, issues?, created?, revised?, run_settings?, profile?, account?, owner_machine?, project?, order?, lane?, beam?, front?, on_land?, discussed?, parked?, triage_skip?, motif_reason?, recur?, recur_at?, script?, holds?, origin_branch?, review_pull_request?, budget?, end_pull_request?, evaluation?, goal_need?, followup_off?, why?}",
		Short:       "create or update a single task",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to add work or an idea to the board, or change an entry.
A "notice" names siblings to chain or give touches, a "warning" operator or orch steps.

Fields:
  "slug"       string — unique id, required
  "title", "brief", "body", "status" string — brief is one line, body markdown
  "depends_on" array  — slugs waited on; <hub shortname>:<slug> for a hub in lym creel hubs
  "touches"    array  — paths it changes; [] clears
  "isolated", "followup_off" bool — no dependencies by design, no follow-up note
  "kind"      string — "task", "note", "project" or "action", default "note"
  "labels"     array  — replaces the list; a task needs a type label, a note exactly one
  "recipe"    string — "darn", "tapestry", "hardener" or "motif"; default ` + boardKeyName("default_recipe") + `
  "priority"   string — a note's "high", "normal" or "low"; "normal" clears
  "short_name" string — label; default the slug
  "issues"     array  — hub issues
  "created", "revised" string — RFC 3339 creation and scope change
  "run_settings" object — config keys per module; {} clears; beam.pull_request, beam.land_notice,
    beam.autonomy, beam.run_watch, beam.window_placement, beam.plan_ahead and beam.gate_host are per task
  "profile"    string — a "lym board profiles" name; "" clears
  "account"    string — "auto" or a letter of claude.account_letters; "" clears
  "project"    string — its open project; "" for none
  "order"      array  — a project's member slugs
  "lane"       string — "fast" starts its tasks first; "" clears
  "parked", "triage_skip", "motif_reason" string — a reason; "" clears
  "recur", "recur_at" string — daily, weekly or monthly, at "Monday 06:00"; "" clears
  "script", "holds" — an action's script and held slugs
  "budget", "end_pull_request", "evaluation", "goal_need" — lym board policy goal

Example:
  lym board upsert '{"slug":"my-task","title":"My Task","kind":"task","labels":["enhancement"]}'` + slugLimitNote(),
		RunE: func(cmd *cobra.Command, args []string) error {
			return clihelp.WrapRun(func(out io.Writer, args []string) int {
				if len(args) == 0 {
					return outputError(out, "json payload required")
				}
				fields := map[string]any{}
				decodeErr := json.Unmarshal([]byte(args[0]), &fields)
				if bodyFile != "" {
					// Runs before the decode error is reported, so a "-" payload gets the stdin refusal.
					if fields == nil {
						fields = map[string]any{}
					}
					if err := applyBodyFile(fields, bodyFile, args[0], cmd.InOrStdin()); err != nil {
						return outputError(out, err.Error())
					}
				}
				if decodeErr != nil {
					return outputError(out, fmt.Sprintf("invalid json: %v", decodeErr))
				}
				why, err := takeWhy(fields)
				if err != nil {
					return outputError(out, err.Error())
				}
				var record []byte
				if recordFile != "" {
					var err error
					if record, err = readRecordFile(recordFile); err != nil {
						return outputError(out, err.Error())
					}
				}
				notice, err := prepareEntrySettings(board(), fields, strandNameFromEnv(), checks)
				if err != nil {
					return outputError(out, err.Error())
				}
				var result boardengine.UpsertResult
				if recordFile != "" {
					var report boardengine.WriteReport
					result.Task, report, err = board().WithWhy(why).UpsertTaskWithRecord(fields, record, recordsBranchLive)
					result.Siblings, result.StepsWarning, result.RenderWarning = report.Siblings, report.StepsWarning, report.RenderWarning
				} else {
					result, err = board().WithWhy(why).UpsertTaskReporting(fields)
				}
				if err != nil {
					return outputError(out, err.Error())
				}
				return outputOkWithNoticeAndWarning(out, map[string]any{"task": result.Task},
					joinNotices(notice, result.ProjectNotice, siblingNotice(result.Siblings)), joinNotices(result.RecordWarning, result.StepsWarning, result.RenderWarning))
			})(cmd, args)
		},
	}
	upsertCmd.Flags().StringVar(&bodyFile, "body-file", "", `read the task's "body" from this file, or from stdin when "-"`)
	upsertCmd.Flags().StringVar(&recordFile, "record-file", "", "replace the entry's stored decision record with this file in the same write; a path only, stdin is not read")

	// A typo'd wrapper (e.g. "taks") errors;
	// an absent or empty tasks array also errors (nothing to upsert is a mistake).
	upsertBatchCmd := &cobra.Command{
		Use:         "upsert-batch {tasks: [<task>], why?}",
		Short:       "create or update several tasks in one atomic write",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to file or change entries that belong together, so that all are written or none.

An absent or empty "tasks" array is an error. Each task element uses the same fields as
"lym board upsert".
The "notice" names the project chosen for a run agent's new note, and siblings sharing a new depends_on and paths, or labels where touches are missing; a "warning" names, per task, steps left to the operator or orch.

Field:
  "tasks" array — one or more task objects (each with "slug" required)

Example:
  lym board upsert-batch '{"tasks":[{"slug":"t1","title":"One","kind":"task","labels":["bug"]},{"slug":"t2","title":"Two","kind":"task","labels":["bug"]}]}'` + slugLimitNote(),
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			if len(args) == 0 {
				return outputError(out, "json payload required")
			}

			// Decode into a map to detect unknown wrapper keys.
			var raw map[string]any
			if err := json.Unmarshal([]byte(args[0]), &raw); err != nil {
				return outputError(out, fmt.Sprintf("invalid json: %v", err))
			}

			if err := refuseUnknownKey(upsertBatchPayload, raw); err != nil {
				return outputError(out, err.Error())
			}
			why, err := takeWhy(raw)
			if err != nil {
				return outputError(out, err.Error())
			}

			tasksVal, hasTasksKey := raw["tasks"]
			if !hasTasksKey || tasksVal == nil {
				return outputError(out, "missing required field: tasks")
			}
			tasksArr, ok := tasksVal.([]any)
			if !ok {
				return outputError(out, "tasks must be an array")
			}
			if len(tasksArr) == 0 {
				return outputError(out, "tasks array must not be empty")
			}

			tasks := make([]map[string]any, len(tasksArr))
			var notices []string
			for i, v := range tasksArr {
				m, ok := v.(map[string]any)
				if !ok {
					return outputError(out, fmt.Sprintf("tasks[%d] must be an object", i))
				}
				notice, err := prepareEntrySettings(board(), m, strandNameFromEnv(), checks)
				if err != nil {
					return outputError(out, fmt.Sprintf("tasks[%d]: %v", i, err))
				}
				if notice != "" {
					notices = append(notices, notice)
				}
				tasks[i] = m
			}

			report, err := board().WithWhy(why).UpsertTasksBatch(tasks)
			if err != nil {
				return outputError(out, err.Error())
			}
			return outputOkWithNoticeAndWarning(out, map[string]any{"count": len(tasks)},
				joinNotices(append(notices, report.ProjectNotice, siblingNotice(report.Siblings))...), joinNotices(report.StepsWarning, report.RenderWarning))
		}),
	}

	setStatusCmd := &cobra.Command{
		Use:         "set-status {slug|id|handle, status, why?}",
		Short:       "set the status of a task, or release it with null",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to release a task so its work may start, hold it back, or record where it stands.
A new task is "draft"; null releases it, leaving no status, and "" gives "draft" again. An entry that has a run refuses "draft", naming the pause and the cancel.
Null on a project with no status also releases its draft member tasks, named in the notice. Null on a project with a run status or done is refused, naming the release of each draft member.
Null also releases a draft or failed action, and "draft" holds back a released one; no other status write on an action passes.
Fields:
  "slug"   string      — task slug (one of slug, id or handle)
  "id"     integer     — numeric task ID (one of slug, id or handle)
  "handle" string      — task handle, such as T4 (one of slug, id or handle)
  "status" string|null — new value; null releases a draft task

Examples:
  lym board set-status '{"slug":"my-task","status":"active"}'
  lym board set-status '{"id":96,"status":null}'` + slugLimitNote(),
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			if len(args) == 0 {
				return outputError(out, "json payload required")
			}
			// An absent status key is refused while an explicit null clears the status, so a typo cannot silently clear it.
			selector, m, err := resolveLookup([]byte(args[0]), setStatusCommandPayload)
			if err != nil {
				return outputError(out, err.Error())
			}
			why, err := takeWhy(m)
			if err != nil {
				return outputError(out, err.Error())
			}
			var status *string
			if sv := m["status"]; sv != nil {
				s, ok := sv.(string)
				if !ok {
					return outputError(out, "status must be a string or null")
				}
				status = &s
			}

			released, renderWarning, err := board().WithWhy(why).SetStatusReleasingProject(selector, status)
			if err != nil {
				return outputError(out, err.Error())
			}
			notice := ""
			if len(released) > 0 {
				notice = "released the project's draft member tasks with it: " + strings.Join(released, ", ")
			}
			return outputOkWithNoticeAndWarning(out, map[string]any{}, notice, renderWarning)
		}),
	}

	removeCmd := &cobra.Command{
		Use:         "remove {slug|id|handle, why?}",
		Short:       "remove a task",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to drop an entry filed by mistake or no longer wanted.
Errors if the task is not found, and its handle's number is freed.
Removing a project is refused while a member not done names it, naming each; upsert kind changes are judged alike.
A project removed before it landed stays in its waiters' depends_on, and they start only once set-deps takes it out.

Fields:
  "slug"   string  — task slug (one of slug, id or handle)
  "id"     integer — numeric task ID (one of slug, id or handle)
  "handle" string  — task handle, such as T4 (one of slug, id or handle)

Examples:
  lym board remove '{"slug":"my-task"}'
  lym board remove T4` + slugLimitNote(),
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			if len(args) == 0 {
				return outputError(out, "json payload required")
			}
			selector, m, err := resolveLookup([]byte(args[0]), removePayload)
			if err != nil {
				return outputError(out, err.Error())
			}
			why, err := takeWhy(m)
			if err != nil {
				return outputError(out, err.Error())
			}
			renderWarning, err := board().WithWhy(why).RemoveTaskReporting(selector)
			if err != nil {
				return outputError(out, err.Error())
			}
			return outputOkWithNoticeAndWarning(out, map[string]any{}, "", renderWarning)
		}),
	}

	var getBody, getRecord bool
	getCmd := &cobra.Command{
		Use:         "get {slug|id|handle}",
		Short:       "fetch a single task, or its body or decision record alone",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to read an entry in full before acting on it, or to take its body out to edit as a file.
The result is the envelope {"task": {...}}, and {"task":null} if not found (not an error).
A task's "owner_machine" is the machine that owns it: the owner it reads as through its beam, or through root.
A chore also has "recur_text", its line, and "recur_next", its next filing (RFC 3339), if it will file one.
A project's envelope also carries "members", the entries whose project is this one, in README order:
"open" holds those not done and "done" the done ones, each member as its handle, slug, kind and status.
--body writes nothing for an empty body, and errors for an absent target: there is no task:null to print.
A task whose run's Discussion was approved carries "discussed": true, and --record writes its stored
decision record alone, verbatim, with no envelope. --record is an error for an absent entry, an entry
that is not discussed, a discussed entry whose record file is missing, and beside --body.
To edit a body: lym board get ... --body > body.md, edit, then
upsert --body-file body.md (merge --body-file takes it too).

Fields:
  "slug"   string  — task slug (one of slug, id or handle)
  "id"     integer — numeric task ID (one of slug, id or handle)
  "handle" string  — task handle, such as B4 (one of slug, id or handle)

Examples:
  lym board get '{"id":96}'
  lym board get B4
  lym board get '{"slug":"my-task"}' --body
  lym board get '{"slug":"my-task"}' --record` + slugLimitNote(),
		RunE: func(cmd *cobra.Command, args []string) error {
			return clihelp.WrapRun(func(out io.Writer, args []string) int {
				if len(args) == 0 {
					return outputError(out, "json payload required")
				}
				if getBody && getRecord {
					return outputError(out, "--body and --record each print one field: pass one of them")
				}
				selector, _, err := resolveLookup([]byte(args[0]), lookupPayload)
				if err != nil {
					return outputError(out, err.Error())
				}
				task, found, err := board().GetTask(selector)
				if err != nil {
					return outputError(out, err.Error())
				}
				if getBody {
					if !found {
						return outputError(out, fmt.Sprintf("no entry %v: check the slug, id or handle with lym board list", selector))
					}
					if _, err := io.WriteString(out, task.Body); err != nil {
						return outputError(out, err.Error())
					}
					return 0
				}
				if getRecord {
					if !found {
						return outputError(out, fmt.Sprintf("no entry %v: check the slug, id or handle with lym board list", selector))
					}
					if !task.Discussed {
						return outputError(out, fmt.Sprintf("entry %q has no decision record: lym stores one when its run's Discussion is approved, or with `lym loom decision store` on a run past that approval", task.Slug))
					}
					record, held, err := board().DecisionRecord(task.Slug)
					if err != nil {
						return outputError(out, err.Error())
					}
					if !held {
						return outputError(out, fmt.Sprintf("entry %q is flagged discussed but has no %s: after a rename the record may remain at the old slug's %s, and the entry's next Discussion approval stores it again", task.Slug, boardengine.DecisionFileName(task.Slug), boardengine.DecisionFileName("<slug>")))
					}
					if _, err := out.Write(record); err != nil {
						return outputError(out, err.Error())
					}
					return 0
				}
				if found {
					if task.OwnerMachine == "" && (task.Kind == boardengine.KindTask || task.Kind == boardengine.KindProject) {
						if task.OwnerMachine, err = board().EffectiveOwner(task.Slug); err != nil {
							return outputError(out, err.Error())
						}
					}
					parentBeam, err := board().ParentBeamOf(task.Slug)
					if err != nil {
						return outputError(out, err.Error())
					}
					var members *projectMembers
					if task.Kind == boardengine.KindProject {
						listed, err := board().ListMembersBrief(task.Slug, nil)
						if err != nil {
							return outputError(out, err.Error())
						}
						members = splitMembers(listed)
					}
					return outputGetTask(out, board(), &task, parentBeam, members)
				}
				return outputGetTask(out, board(), nil, "", nil)
			})(cmd, args)
		},
	}
	getCmd.Flags().BoolVar(&getBody, "body", false, "write the entry's body alone, verbatim, instead of the JSON envelope")
	getCmd.Flags().BoolVar(&getRecord, "record", false, "write the entry's stored decision record alone, verbatim, instead of the JSON envelope")

	var listText bool
	var listLabels []string
	var listSort, listProject string
	listCmd := &cobra.Command{
		Use:         "list",
		Short:       "list all tasks with computed fields",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to see what stands on the board and pick what to work on next.
Entries come in README order with computed fields (layer, has_proposal),
beside "prime_owner", the machine that owns the hub's prime ("" when none is recorded).
A task's "owner_machine" is its effective owner, its beam's or root's; only a beam project records one.
With --text, print a "prime owner: <machine>" line ("none" when none is recorded),
then the compact one-line-per-task listing (handle, kind, priority, age, time since last revision, slug, title, labels,
"project <slug>" for an entry under a project, the account, "after <names>" of unmet dependencies (ten:T3 is another hub's),
"q<n>" for a released task's place in its release queue, "GOAL: <state>" for a goal project, [status], "script <name>" for an action) instead of JSON; errors stay JSON.
A released task's "queue" is its 1-based place in its parent's release queue; "lym board queue" moves it.
An entry's "pending" lists its dependencies not yet met, a note's included, and its "project" is the slug of its project, absent when it has none.
Its "parked" is the reason of the park it stands under, its own or its project's, and "parked_by" the entry carrying that park; a --text row ends with either.
An entry's "parent_beam" is the slug of the beam above it, "root" when the prime is its parent.
--project keeps done members too, and refuses a slug that names no project.
A --label that is in neither ` + boardKeyName("types") + ` nor ` + boardKeyName("labels") + ` and that no entry carries is refused.
Under --sort an entry without the date goes last, and ties keep README order.

Examples:
  lym board list
  lym board list --text
  lym board list --text --sort age
  lym board list --text --project my-project
  lym board list --label bug --label enhancement`,
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			var tasks []boardengine.BriefTask
			var err error
			if listProject != "" {
				tasks, err = board().ListMembersBrief(listProject, listLabels)
			} else {
				tasks, err = board().ListTasksBrief(listLabels)
			}
			if err != nil {
				return outputError(out, err.Error())
			}
			if err := sortByDate(tasks, listSort); err != nil {
				return outputError(out, err.Error())
			}
			primeOwner, err := board().PrimeOwner()
			if err != nil {
				return outputError(out, err.Error())
			}
			if !listText {
				return output.Ok(out, map[string]any{"prime_owner": primeOwner, "tasks": tasks})
			}
			// A label filter keeps only entries carrying the label, and the root carries none;
			// a project filter keeps only that project's members, and the root is no entry's member.
			// The root has no dates, so a date-sorted listing puts it last, as it does any undated entry.
			if len(listLabels) == 0 && listProject == "" {
				if listSort != "" {
					tasks = append(tasks, boardengine.RootProjectBrief())
				} else {
					tasks = withRootProjectRow(tasks)
				}
			}
			if _, err := io.WriteString(out, primeOwnerLine(primeOwner)+RenderCompact(tasks, accountCells(tasks), time.Now())); err != nil {
				return outputError(out, err.Error())
			}
			return 0
		}),
	}
	listCmd.Flags().BoolVar(&listText, "text", false, "print the compact one-line-per-task listing instead of JSON; its P0 row, shown without --label or --project, is the root project, the prime, and is absent from the JSON")
	listCmd.Flags().StringVar(&listSort, "sort", "", "order by date instead of README order: age (oldest first) or revised (longest unrevised first)")
	listCmd.Flags().StringArrayVar(&listLabels, "label", nil, "keep only entries carrying this label; repeatable, all must match")
	listCmd.Flags().StringVar(&listProject, "project", "", "keep only the members of this project, or with root the entries under no project or a project not on the board")

	listFullCmd := &cobra.Command{
		Use:         "list-full",
		Short:       "list all tasks as stored in board.json",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long:        `Can be used to filter or script over fields of the entries that "lym board list" leaves out.`,
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			tasks, err := board().ListTasksFull()
			if err != nil {
				return outputError(out, err.Error())
			}
			return outputListFull(out, tasks)
		}),
	}

	var mergeBodyFile string
	mergeCmd := &cobra.Command{
		Use:         "merge {remove_slugs?, upsert: <task>, set_status?: {slug|id|handle, status}, why?}",
		Short:       "remove tasks, upsert one and set a status in one atomic write, to fold entries together",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to fold entries that cover the same work into one, without losing their issues or waits.

It removes the tasks, upserts one and sets the status in one atomic write. The "notice" names the project chosen for a run agent's new note, and siblings sharing a new depends_on and paths, or labels where touches are missing; a "warning" names steps left to the operator or orch.

Fields:
  "remove_slugs" array  — slug strings to remove (optional)
  "upsert"       object — task to create or update (required; same fields as "lym board upsert")
  "set_status"   object — status to set after upsert (optional); names the task by one of slug, id or handle:
    "slug"   string      — task slug
    "id"     integer     — numeric task ID
    "handle" string      — task handle, such as T4
    "status" string|null — new status; null releases a draft task

A task the merge creates is "draft", and a "set_status" of null releases it. The upserted entry takes over the removed entries' issues, after its own, whether or not the payload names "issues". An open entry's unmet wait on a removed entry moves to it, bar a running action's, and a move that closes a cycle is refused. An action's hold on a removed open task moves to the upserted entry too, a running action's included; the merge is refused when the upserted entry is then no open task, or is a front task, unless the merge removes the action too.

--body-file is refused when the payload's "upsert" also carries "body", when the payload argument is itself "-"
(stdin can feed only one of them), and when the file holds a CLI error envelope line outside a code block
fenced at most three spaces in (a failed verb's captured output). Every other field still comes from the payload.

Example:
  lym board merge '{"remove_slugs":["old"],"upsert":{"slug":"new","title":"New"},"set_status":{"slug":"new","status":"active"}}'` + slugLimitNote(),
		RunE: func(cmd *cobra.Command, args []string) error {
			return clihelp.WrapRun(func(out io.Writer, args []string) int {
				if len(args) == 0 {
					return outputError(out, "json payload required")
				}

				// Decode into a map first to detect unknown top-level keys.
				var raw map[string]any
				decodeErr := json.Unmarshal([]byte(args[0]), &raw)
				if decodeErr != nil && mergeBodyFile != "" {
					// Runs before the decode error is reported,
					// so a "-" payload gets the stdin refusal.
					if err := applyBodyFile(map[string]any{}, mergeBodyFile, args[0], cmd.InOrStdin()); err != nil {
						return outputError(out, err.Error())
					}
				}
				if decodeErr != nil {
					return outputError(out, fmt.Sprintf("invalid json: %v", decodeErr))
				}

				// A stale set_phase errors rather than being silently dropped,
				// which would skip the status step with no feedback.
				if err := refuseUnknownKey(mergePayload, raw); err != nil {
					return outputError(out, err.Error())
				}
				why, err := takeWhy(raw)
				if err != nil {
					return outputError(out, err.Error())
				}

				var removeSlugs []string
				if rsVal, ok := raw["remove_slugs"]; ok && rsVal != nil {
					rsArr, ok := rsVal.([]any)
					if !ok {
						return outputError(out, "remove_slugs must be an array")
					}
					for _, v := range rsArr {
						s, ok := v.(string)
						if !ok {
							return outputError(out, "remove_slugs elements must be strings")
						}
						removeSlugs = append(removeSlugs, s)
					}
				}

				upsertVal, hasUpsert := raw["upsert"]
				if !hasUpsert || upsertVal == nil {
					return outputError(out, "missing required field: upsert")
				}
				upsertFields, ok := upsertVal.(map[string]any)
				if !ok {
					return outputError(out, "upsert must be an object")
				}
				if mergeBodyFile != "" {
					if err := applyBodyFile(upsertFields, mergeBodyFile, args[0], cmd.InOrStdin()); err != nil {
						return outputError(out, err.Error())
					}
				}

				var setStatusPtr *boardengine.MergeStatusUpdate
				if ssVal, ok := raw["set_status"]; ok && ssVal != nil {
					ssBytes, err := json.Marshal(ssVal)
					if err != nil {
						return outputError(out, fmt.Sprintf("set_status: marshal error: %v", err))
					}
					selector, ssMap, err := resolveLookup(ssBytes, mergePayload.nested["set_status"])
					if err != nil {
						return outputError(out, "set_status: "+err.Error())
					}
					var status *string
					if sv := ssMap["status"]; sv != nil {
						s, ok := sv.(string)
						if !ok {
							return outputError(out, "set_status.status must be a string or null")
						}
						status = &s
					}
					setStatusPtr = &boardengine.MergeStatusUpdate{Selector: selector, Status: status}
				}

				notice, err := prepareEntrySettings(board(), upsertFields, strandNameFromEnv(), checks)
				if err != nil {
					return outputError(out, err.Error())
				}
				task, report, err := board().WithWhy(why).MergeTasks(removeSlugs, upsertFields, setStatusPtr)
				if err != nil {
					return outputError(out, err.Error())
				}
				return outputOkWithNoticeAndWarning(out, map[string]any{"task": task},
					joinNotices(notice, report.ProjectNotice, siblingNotice(report.Siblings)), joinNotices(report.StepsWarning, report.RenderWarning))
			})(cmd, args)
		},
	}
	mergeCmd.Flags().StringVar(&mergeBodyFile, "body-file", "", `read the upsert's "body" from this file, or from stdin when "-"`)

	// depends_on is required: an absent key is an error, while an explicit [] clears the list.
	// That separates an intentional clear from a typo that would otherwise silently wipe the list.
	setDepsCmd := &cobra.Command{
		Use:         "set-deps {slug|id|handle, depends_on, why?}",
		Short:       "replace an entry's depends_on list",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to add or drop what an entry waits for, so its work starts only once that is there.
An action takes no wait on an entry inside an open beam, and no change while it runs or once it is done.
A note's depends_on survives promote. An entry waiting on a note waits until the note becomes a task and lands, or is removed; a note of type user and a setup step each also meet the wait once their status is done.
An absent "depends_on" is an error; an explicit [] clears the list. The "notice" names siblings sharing a new depends_on and paths, or labels where touches are missing.

Fields:
  "slug"       string  — task slug (one of slug, id or handle)
  "id"         integer — numeric task ID (one of slug, id or handle)
  "handle"     string  — task handle, such as T4 (one of slug, id or handle)
  "depends_on" array   — complete list of dependency slugs, <hub shortname>:<slug> for an entry of a hub lym creel hubs lists; replaces existing list (required)

Example:
  lym board set-deps '{"slug":"my-task","depends_on":["dep-a","dep-b"]}'` + slugLimitNote(),
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			if len(args) == 0 {
				return outputError(out, "json payload required")
			}

			selector, m, err := resolveLookup([]byte(args[0]), setDepsPayload)
			if err != nil {
				return outputError(out, err.Error())
			}

			dependsOn, err := dependsOnList(m["depends_on"])
			if err != nil {
				return outputError(out, err.Error())
			}
			why, err := takeWhy(m)
			if err != nil {
				return outputError(out, err.Error())
			}

			report, err := board().WithWhy(why).SetDeps(selector, dependsOn)
			if err != nil {
				return outputError(out, err.Error())
			}
			return outputOkWithNoticeAndWarning(out, map[string]any{}, siblingNotice(report.Siblings), report.RenderWarning)
		}),
	}

	return []*cobra.Command{
		upsertCmd,
		upsertBatchCmd,
		setStatusCmd,
		removeCmd,
		getCmd,
		listCmd,
		listFullCmd,
		mergeCmd,
		setDepsCmd,
	}
}

// The orders `list --sort` accepts: oldest creation first, or longest since the last revision first.
const (
	sortByAge     = "age"
	sortByRevised = "revised"
)

// sortByDate reorders tasks stably by the date order names, oldest first, with an unknown date last.
// order must be "age", "revised" or empty, and an empty order leaves tasks as they are.
func sortByDate(tasks []boardengine.BriefTask, order string) error {
	var date func(boardengine.BriefTask) time.Time
	switch order {
	case "":
		return nil
	case sortByAge:
		date = func(t boardengine.BriefTask) time.Time { return t.Created }
	case sortByRevised:
		date = func(t boardengine.BriefTask) time.Time { return t.Revised }
	default:
		return fmt.Errorf("sort %q is not one of %s, %s: pass one of them, or drop --sort for README order", order, sortByAge, sortByRevised)
	}
	slices.SortStableFunc(tasks, func(a, b boardengine.BriefTask) int {
		da, db := date(a), date(b)
		if da.IsZero() != db.IsZero() {
			if da.IsZero() {
				return 1
			}
			return -1
		}
		return da.Compare(db)
	})
	return nil
}

// writeListing prints tasks as the compact listing when text is set and as the JSON list envelope otherwise,
// and returns the exit code.
func writeListing(out io.Writer, tasks []boardengine.BriefTask, text bool) int {
	if !text {
		return outputListBrief(out, tasks)
	}
	if _, err := io.WriteString(out, RenderCompact(tasks, nil, time.Now())); err != nil {
		return outputError(out, err.Error())
	}
	return 0
}

// resolveLookup decodes a payload that addresses one entry by slug, id or handle.
// It validates the payload against keys and returns the selector and the decoded map.
// keys declares the slug|id|handle group and any further keys;
// each of its required keys must be present, and a null value counts as present.
// A raw payload that is a bare handle, such as B4, reads as {"handle":"B4"}.
// Any other bare slug, such as my-task, reads as {"slug":"my-task"}.
func resolveLookup(raw []byte, keys payloadKeys) (any, map[string]any, error) {
	var m map[string]any
	if _, _, ok := boardengine.ParseHandle(string(raw)); ok {
		m = map[string]any{"handle": string(raw)}
	} else if isBareSlug(string(raw)) {
		m = map[string]any{"slug": string(raw)}
	} else if err := json.Unmarshal(raw, &m); err != nil {
		return nil, nil, fmt.Errorf("invalid json: %v", err)
	}
	if err := refuseUnknownKey(keys, m); err != nil {
		return nil, nil, err
	}
	selector, err := lookupSelector(m)
	if err != nil {
		return nil, nil, err
	}
	for _, key := range keys.required {
		if _, ok := m[key]; !ok {
			return nil, nil, fmt.Errorf("missing required field: %s", key)
		}
	}
	return selector, m, nil
}

// isBareSlug reports whether raw has the shape of a slug standing alone:
// a letter first, then only letters, digits, hyphens, underscores and dots.
// No JSON object has that shape, so the reading never shadows a payload.
func isBareSlug(raw string) bool {
	for i, r := range raw {
		if unicode.IsLetter(r) {
			continue
		}
		if i == 0 || !(unicode.IsDigit(r) || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return raw != ""
}

// lookupSelector returns the selector that m addresses.
// The selector is the slug string, the integral float64 id, or the boardengine.Handle.
// m must hold exactly one of slug, id or handle.
func lookupSelector(m map[string]any) (any, error) {
	given := 0
	for _, key := range entrySelector {
		if _, ok := m[key]; ok {
			given++
		}
	}
	if given == 0 {
		return nil, fmt.Errorf("one of slug, id or handle is required")
	}
	if given > 1 {
		return nil, fmt.Errorf("only one of slug, id or handle may be given")
	}

	if handleVal, hasHandle := m["handle"]; hasHandle {
		handle, ok := handleVal.(string)
		if !ok {
			return nil, fmt.Errorf("handle must be a string")
		}
		if _, _, ok := boardengine.ParseHandle(handle); !ok {
			return nil, fmt.Errorf("handle %q is not a letter followed by a number, such as T4: check it with lym board list --text", handle)
		}
		return boardengine.Handle(handle), nil
	}

	if _, hasSlug := m["slug"]; hasSlug {
		slugStr, ok := m["slug"].(string)
		if !ok || slugStr == "" {
			return nil, fmt.Errorf("slug must be a non-empty string")
		}
		return slugStr, nil
	}

	switch v := m["id"].(type) {
	case float64:
		if v != math.Trunc(v) {
			return nil, fmt.Errorf("id must be an integer")
		}
		return v, nil
	default:
		return nil, fmt.Errorf("id must be a number")
	}
}

// outputError writes {"ok":false,"error":"..."} and returns exit code 1.
func outputError(out io.Writer, message string) int {
	return output.Err(out, message)
}

// outputSuccess writes {"ok":true} and returns exit code 0.
func outputSuccess(out io.Writer) int {
	return output.Ok(out, map[string]any{})
}

// joinNotices joins its non-empty notices with newlines.
func joinNotices(notices ...string) string {
	nonEmpty := make([]string, 0, len(notices))
	for _, notice := range notices {
		if notice != "" {
			nonEmpty = append(nonEmpty, notice)
		}
	}
	return strings.Join(nonEmpty, "\n")
}

// outputOkWithNoticeAndWarning writes envelope's fields beside "ok":true and returns exit code 0.
// It adds a "notice" field when notice is not empty and a "warning" field when warning is not empty.
func outputOkWithNoticeAndWarning(out io.Writer, envelope map[string]any, notice, warning string) int {
	if notice != "" {
		envelope["notice"] = notice
	}
	if warning != "" {
		envelope["warning"] = warning
	}
	return output.Ok(out, envelope)
}

// outputListBrief writes {"ok":true,"tasks":[...]} with BriefTask objects and returns exit code 0.
func outputListBrief(out io.Writer, tasks []boardengine.BriefTask) int {
	return output.Ok(out, map[string]any{"tasks": tasks})
}

// outputListFull writes {"ok":true,"tasks":[...]} with full Task objects and returns exit code 0.
func outputListFull(out io.Writer, tasks []boardengine.Task) int {
	return output.Ok(out, map[string]any{"tasks": tasks})
}
