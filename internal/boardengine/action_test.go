// action_test.go holds the rows on actions:
// which writes an action takes, from whom, the stamp of the operator's release and its place in the rendered board.

package boardengine_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/actionconfig"
	"github.com/Knatte18/loomyard/internal/boardengine"
)

// actionRow is one write over a board whose hub configures two scripts.
// The script deploy leaves its release to the operator and lets its actions hold landings,
// and publish does neither.
type actionRow struct {
	name string
	// seed holds the board.json entries the write starts from.
	seed []string
	// strand is the writing session, empty for the operator.
	strand string
	write  func(b *boardengine.Board) error
	// refusal is text of the refusal the write must meet, empty for a write that must pass.
	refusal string
	// status, stamp and script are what the action a holds after a write that passes.
	status, stamp, script string
	// stampCommit is the one commit the operator's release holds for after that write.
	stampCommit string
	// holds are the slugs whose landing the action holds after that write, joined by commas.
	holds string
	// run and commit are the facts of the action's last run after that write,
	// and failure is text of its failure.
	run, commit, failure string
	// deaths is the action's count of runner deaths after that write.
	deaths int
}

// The sessions the rows write from beside the operator.
const (
	actionOrch     = "ly:orch"
	actionRunAgent = "ly:some-task:weaver"
)

// actionEntry is the board.json entry of the action a at status, which `null` releases, with further members in extra.
func actionEntry(status, extra string) string {
	return `{"id":1,"handle":"A1","slug":"a","title":"Ship it","kind":"action","labels":[],"issues":[],"script":"deploy","status":` + status + extra + `}`
}

// otherActionEntry is the board.json entry of a second action, b, at status, with further members in extra.
func otherActionEntry(status, extra string) string {
	return strings.NewReplacer(`"id":1`, `"id":2`, `"A1"`, `"A2"`, `"slug":"a"`, `"slug":"b"`).Replace(actionEntry(status, extra))
}

// publishEntry is the board.json entry of the action a at status, which names the script publish,
// with further members in extra.
func publishEntry(status, extra string) string {
	return strings.Replace(actionEntry(status, extra), `"script":"deploy"`, `"script":"publish"`, 1)
}

// entryID returns an id for the entry slug, apart from the action's and from those of the other slugs the rows use.
func entryID(slug string) string {
	id := 0
	for _, letter := range slug {
		id += int(letter)
	}
	return strconv.Itoa(id)
}

// taskEntry is the board.json entry of the task slug at status, with further members in extra.
func taskEntry(slug, status, extra string) string {
	return `{"id":` + entryID(slug) + `,"slug":"` + slug + `","title":"T","kind":"task","labels":["bug"],"issues":[],"status":` + status + extra + `}`
}

// beamEntry is the board.json entry of the open beam slug, under project when it is not empty.
func beamEntry(slug, project string) string {
	return `{"id":` + entryID(slug) + `,"slug":"` + slug + `","title":"B","kind":"project","labels":["bug"],"issues":[],"beam":true,"project":"` + project + `"}`
}

// actionUpsert returns the upsert of fields on the action a.
func actionUpsert(fields map[string]any) func(b *boardengine.Board) error {
	return func(b *boardengine.Board) error {
		payload := map[string]any{"slug": "a"}
		for key, value := range fields {
			payload[key] = value
		}
		_, err := b.UpsertTask(payload)
		return err
	}
}

// setActionStatus returns the set-status write that gives the action a status.
func setActionStatus(status *string) func(b *boardengine.Board) error {
	return func(b *boardengine.Board) error { return b.SetStatus("a", status) }
}

// mergeHeldInto returns the merge that removes the task t and keeps the entry slug.
func mergeHeldInto(slug string) func(b *boardengine.Board) error {
	return func(b *boardengine.Board) error {
		_, _, err := b.MergeTasks([]string{"t"}, map[string]any{"slug": slug}, nil)
		return err
	}
}

// actionVerbRows returns the rows on actions.
func actionVerbRows() []verbRow {
	rows := append(actionPayloadRows(), actionStatusRows()...)
	rows = append(rows, actionReleaseRows()...)
	rows = append(rows, actionWaitRows()...)
	rows = append(rows, actionHoldRows()...)
	rows = append(rows, actionRunRows()...)
	verbs := make([]verbRow, 0, len(rows)+1)
	for _, row := range rows {
		verbs = append(verbs, verbRow{name: "action/" + row.name, facade: func(t *testing.T, _ *boardengine.Board, _ string) {
			b, _ := newActionBoard(t, row.strand, row.seed...)
			err := row.write(b)
			if row.refusal != "" {
				if err == nil || !strings.Contains(err.Error(), row.refusal) {
					t.Errorf("write error = %v; want a refusal holding %q", err, row.refusal)
				}
				return
			}
			if err != nil {
				t.Fatalf("write error = %v; want nil", err)
			}
			got := mustGetEntry(t, b, "a")
			status := ""
			if got.Status != nil {
				status = *got.Status
			}
			if got.Handle != "A1" || status != row.status || got.OperatorRelease != row.stamp || got.Script != row.script {
				t.Errorf("action = handle %s, status %q, stamp %q, script %q; want A1, %q, %q, %q",
					got.Handle, status, got.OperatorRelease, got.Script, row.status, row.stamp, row.script)
			}
			if got.OperatorReleaseCommit != row.stampCommit {
				t.Errorf("the release holds for the commit %q; want %q", got.OperatorReleaseCommit, row.stampCommit)
			}
			if holds := strings.Join(got.Holds, ","); holds != row.holds {
				t.Errorf("holds = %q; want %q", holds, row.holds)
			}
			if got.ActionRun != row.run || got.ActionCommit != row.commit || (got.ActionFailure == "") != (row.failure == "") || !strings.Contains(got.ActionFailure, row.failure) {
				t.Errorf("last run = %q at %q, failure %q; want %q at %q, a failure holding %q",
					got.ActionRun, got.ActionCommit, got.ActionFailure, row.run, row.commit, row.failure)
			}
			if got.ActionRunnerDeaths != row.deaths {
				t.Errorf("runner deaths = %d; want %d", got.ActionRunnerDeaths, row.deaths)
			}
		}})
	}
	return append(verbs, verbRow{name: "action/shows outside every project", facade: checkActionRender})
}

// newActionBoard returns a board holding the entries seed that writes as strand,
// and the directory the board is kept in.
func newActionBoard(t *testing.T, strand string, seed ...string) (*boardengine.Board, string) {
	t.Helper()
	b, boardPath := newTestBoard(t, func(cfg *boardengine.Config) {
		cfg.StrandName = strand
		cfg.ActionScripts = func() (actionconfig.Config, error) {
			return actionconfig.Config{Scripts: map[string]actionconfig.Script{
				"deploy":  {Command: "./deploy.sh", TimeoutMin: 60, OperatorRelease: true, ReplacesLym: true, HoldsLandings: true},
				"publish": {Command: "./publish.sh", TimeoutMin: 60},
			}}, nil
		}
	})
	seedBoardJSON(t, boardPath, seed...)
	return b, boardPath
}

// actionPayloadRows returns the rows on what an action carries and who writes one.
func actionPayloadRows() []actionRow {
	note := `{"id":1,"slug":"a","title":"N","kind":"note","labels":["bug"],"issues":[]}`
	newAction := map[string]any{"kind": "action", "title": "Ship it", "script": "deploy"}
	rows := []actionRow{
		{name: "a configured script is accepted as a draft", write: actionUpsert(newAction), status: "draft", script: "deploy"},
		{name: "an unknown script is refused naming the configured ones", write: actionUpsert(map[string]any{"kind": "action", "script": "nope"}), refusal: "deploy, publish"},
		{name: "no script is refused", write: actionUpsert(map[string]any{"kind": "action"}), refusal: "has no script"},
		{name: "a script on a note is refused", write: actionUpsert(map[string]any{"labels": bugLabels, "script": "deploy"}), refusal: "only an action names a script"},
		{name: "a note never becomes an action", seed: []string{note}, write: actionUpsert(map[string]any{"kind": "action", "labels": []string{}, "script": "deploy"}), refusal: "no entry changes kind to or from action"},
		{name: "an action never becomes a note", seed: []string{actionEntry(`"draft"`, "")}, write: actionUpsert(map[string]any{"kind": "note"}), refusal: "no entry changes kind to or from action"},
		{name: "an action is not promoted", seed: []string{actionEntry(`"draft"`, "")}, write: func(b *boardengine.Board) error {
			_, err := b.Promote("a")
			return err
		}, refusal: "no entry changes kind to or from action"},
		{name: "a run's agent creates none", strand: actionRunAgent, write: actionUpsert(newAction), refusal: "only the operator and an orch"},
		{name: "a run's agent changes none", seed: []string{actionEntry(`"draft"`, "")}, strand: actionRunAgent, write: actionUpsert(map[string]any{"body": "x"}), refusal: "only the operator and an orch"},
		{name: "a run's agent removes none", seed: []string{actionEntry(`"draft"`, "")}, strand: actionRunAgent, write: func(b *boardengine.Board) error { return b.RemoveTask("a") }, refusal: "only the operator and an orch"},
		{name: "a run's agent renames none", seed: []string{actionEntry(`"draft"`, "")}, strand: actionRunAgent, write: func(b *boardengine.Board) error {
			_, err := b.Rename("a", "b")
			return err
		}, refusal: "only the operator and an orch"},
		{name: "a run's agent withdraws no release with an empty status", seed: []string{actionEntry("null", "")}, strand: actionRunAgent, write: setActionStatus(strPtr("")), refusal: "only the operator and an orch"},
		{name: "a script that left the config stops no other write", seed: []string{strings.Replace(actionEntry(`"draft"`, ""), `"deploy"`, `"gone"`, 1)}, strand: actionOrch, write: actionUpsert(map[string]any{"title": "New"}), status: "draft", script: "gone"},
	}
	foreign := map[string]any{
		"project": "p", "labels": bugLabels, "recipe": "darn", "profile": "wide", "account": "auto",
		"run_settings": map[string]any{"beam": map[string]any{"gate_host": "local"}}, "touches": []string{"internal"},
		"isolated": true, "priority": "high", "lane": "fast", "order": []string{"x"}, "recur": "daily",
		"triage_skip": "later", "motif_reason": "why", "issues": []int{1}, "origin_branch": "b",
		"goal_need": boardengine.GoalNeedNeeded, "lean_quotes": []any{map[string]any{"where": "a", "what": "b"}},
	}
	for field, value := range foreign {
		rows = append(rows, actionRow{name: "the field " + field + " is refused", write: actionUpsert(map[string]any{"kind": "action", "script": "deploy", field: value}), refusal: "has " + field})
	}
	return rows
}

// actionStatusRows returns the rows on the status of an action and on what a running and a done one refuse.
func actionStatusRows() []actionRow {
	running, done := []string{actionEntry(`"running"`, "")}, []string{actionEntry(`"done"`, "")}
	return []actionRow{
		{name: "done by hand is refused", seed: []string{actionEntry("null", "")}, write: setActionStatus(strPtr("done")), refusal: `cannot take status "done"`},
		{name: "running by upsert is refused", seed: []string{actionEntry(`"draft"`, "")}, write: actionUpsert(map[string]any{"status": "running"}), refusal: `cannot take status "running"`},
		{name: "a new action done is refused", write: actionUpsert(map[string]any{"kind": "action", "script": "deploy", "status": "done"}), refusal: `cannot take status "done"`},
		{name: "a released action becomes a draft again", seed: []string{actionEntry("null", `,"operator_release":"deploy"`)}, strand: actionOrch, write: setActionStatus(strPtr("draft")), status: "draft", stamp: "deploy", script: "deploy"},
		{name: "running refuses a release", seed: running, write: setActionStatus(nil), refusal: "is running"},
		{name: "running refuses a status by upsert", seed: running, write: actionUpsert(map[string]any{"status": "draft"}), refusal: "is running"},
		{name: "running refuses a status by merge", seed: append(running, taskEntry("t", `"draft"`, "")), write: func(b *boardengine.Board) error {
			_, _, err := b.MergeTasks(nil, map[string]any{"slug": "t"}, &boardengine.MergeStatusUpdate{Selector: "a", Status: strPtr("done")})
			return err
		}, refusal: "is running"},
		{name: "a pushed status is refused", seed: running, write: func(b *boardengine.Board) error {
			return b.SetStatusPushed(context.Background(), "a", strPtr("done"))
		}, refusal: "only the run of its script"},
		{name: "running refuses its removal", seed: running, write: func(b *boardengine.Board) error { return b.RemoveTask("a") }, refusal: "is running"},
		{name: "running refuses a rename", seed: running, write: func(b *boardengine.Board) error {
			_, err := b.Rename("a", "b")
			return err
		}, refusal: "is running"},
		{name: "running refuses a script", seed: running, write: actionUpsert(map[string]any{"script": "publish"}), refusal: "is running"},
		{name: "running refuses a wait", seed: append(running, taskEntry("t", "null", "")), write: actionUpsert(map[string]any{"depends_on": []string{"t"}}), refusal: "is running"},
		{name: "done refuses a script", seed: done, write: actionUpsert(map[string]any{"script": "publish"}), refusal: "is done"},
		{name: "done refuses a wait", seed: append(done, taskEntry("t", "null", "")), write: actionUpsert(map[string]any{"depends_on": []string{"t"}}), refusal: "is done"},
		{name: "a prune strips a done wait from a running action", seed: []string{actionEntry(`"running"`, `,"depends_on":["t"]`), taskEntry("t", `"done"`, "")}, strand: actionRunAgent, write: func(b *boardengine.Board) error {
			_, err := b.Prune(true)
			return err
		}, status: "running", script: "deploy"},
	}
}

// actionReleaseRows returns the rows on the release of an action and the stamp of the operator's release.
func actionReleaseRows() []actionRow {
	stamped := `,"operator_release":"deploy"`
	lastRun := `,"action_run":"r0","action_machine":"m","action_commit":"c0","action_failure":"exit code 1","action_settled":"2026-01-01T00:00:00Z","action_runner_deaths":2`
	confirmed := stamped + `,"operator_release_commit":"0123456789abcdef"`
	// deploy releases the deploy of one commit and requires the action it released to be the one called slug,
	// and the drafts it left waiting to be those of waiting.
	deploy := func(slug string, waiting ...string) func(b *boardengine.Board) error {
		return func(b *boardengine.Board) error {
			released, held, err := b.ReleaseDeploy("deploy", "0123456789abcdef")
			if err != nil {
				return err
			}
			if strings.Join(held, ",") != strings.Join(waiting, ",") {
				return fmt.Errorf("ReleaseDeploy() left %v waiting; want %v", held, waiting)
			}
			if released.Slug != slug || released.Status != nil || released.OperatorRelease != "deploy" || released.OperatorReleaseCommit != "0123456789abcdef" {
				return fmt.Errorf("ReleaseDeploy() = %+v; want %s released for the commit", released, slug)
			}
			return nil
		}
	}
	return []actionRow{
		{name: "a confirmed deploy releases the draft that waits", seed: []string{actionEntry(`"draft"`, "")}, write: deploy("a"), stamp: "deploy", stampCommit: "0123456789abcdef", script: "deploy"},
		{name: "a confirmed deploy passes over a draft with an open wait and makes its own", seed: []string{actionEntry(`"draft"`, `,"depends_on":["t"]`), taskEntry("t", "null", "")},
			write: deploy("deploy-0123456789", "a"), status: "draft", script: "deploy"},
		{name: "a confirmed deploy releases nothing beside a running one", seed: []string{actionEntry(`"running"`, "")}, write: deploy(""), refusal: "already running"},
		{name: "a confirmed deploy releases nothing beside a released one", seed: []string{actionEntry("null", confirmed)}, write: deploy(""), refusal: "already released"},
		{name: "the operator's own release holds for any commit", seed: []string{actionEntry(`"failed"`, confirmed)}, write: setActionStatus(nil), stamp: "deploy", script: "deploy"},
		{name: "an orch's change of the waits voids a confirmed deploy", seed: []string{actionEntry("null", confirmed), taskEntry("t", "null", "")}, strand: actionOrch,
			write: actionUpsert(map[string]any{"depends_on": []string{"t"}}), status: "draft", script: "deploy"},
		{name: "a payload names no confirmed commit", seed: []string{actionEntry(`"draft"`, "")}, write: actionUpsert(map[string]any{"operator_release_commit": "0123"}), refusal: "operator_release_commit"},
		{name: "an orch's release of a deploy is refused naming the Slack command", seed: []string{actionEntry(`"draft"`, "")}, strand: actionOrch, write: setActionStatus(nil), refusal: "`%lym deploy`"},
		{name: "an orch's release of an operator script is refused", seed: []string{actionEntry(`"draft"`, "")}, strand: actionOrch, write: setActionStatus(nil), refusal: "outside any lym session"},
		{name: "the operator's release stamps the script", seed: []string{actionEntry(`"draft"`, "")}, write: setActionStatus(nil), stamp: "deploy", script: "deploy"},
		{name: "a failed action is released again without the facts of its last run", seed: []string{actionEntry(`"failed"`, lastRun)}, write: setActionStatus(nil), stamp: "deploy", script: "deploy"},
		{name: "an orch's release clears the operator's stamp", seed: []string{publishEntry(`"draft"`, stamped)}, strand: actionOrch, write: setActionStatus(nil), script: "publish"},
		{name: "an orch's change of script voids the release", seed: []string{actionEntry("null", stamped)}, strand: actionOrch, write: actionUpsert(map[string]any{"script": "publish"}), status: "draft", script: "publish"},
		{name: "an orch's change of the waits voids the release", seed: []string{actionEntry("null", stamped), taskEntry("t", "null", "")}, strand: actionOrch, write: actionUpsert(map[string]any{"depends_on": []string{"t"}}), status: "draft", script: "deploy"},
		{name: "the operator's change of script moves the stamp", seed: []string{actionEntry("null", stamped)}, write: actionUpsert(map[string]any{"script": "publish"}), stamp: "publish", script: "publish"},
		{name: "a prune keeps the release", seed: []string{actionEntry("null", stamped+`,"depends_on":["t"]`), taskEntry("t", `"done"`, "")}, strand: actionOrch, write: func(b *boardengine.Board) error {
			_, err := b.Prune(true)
			return err
		}, stamp: "deploy", script: "deploy"},
		{name: "a rename of a wait keeps the release", seed: []string{actionEntry("null", stamped+`,"depends_on":["t"]`), taskEntry("t", "null", "")}, strand: actionOrch, write: func(b *boardengine.Board) error {
			_, err := b.Rename("t", "renamed")
			return err
		}, stamp: "deploy", script: "deploy"},
		{name: "a run agent's merge of a wait moves it and keeps the release", seed: []string{
			actionEntry("null", stamped+`,"depends_on":["t"]`), taskEntry("t", "null", ""), taskEntry("u", "null", ""),
		}, strand: actionRunAgent, write: func(b *boardengine.Board) error {
			if _, _, err := b.MergeTasks([]string{"t"}, map[string]any{"slug": "u"}, nil); err != nil {
				return err
			}
			moved, _, err := b.GetTask("a")
			if err != nil || strings.Join(moved.DependsOn, ",") != "u" {
				return fmt.Errorf("the action waits on %v, %v; want u", moved.DependsOn, err)
			}
			return nil
		}, stamp: "deploy", script: "deploy"},
		{name: "a parked action is not released", seed: []string{actionEntry(`"draft"`, `,"parked":"later"`)}, write: setActionStatus(nil), refusal: `action "a" is parked`},
	}
}

// actionWaitRows returns the rows on what an action may wait on.
func actionWaitRows() []actionRow {
	return []actionRow{
		{name: "a wait inside a beam is refused naming the outermost beam", seed: []string{
			actionEntry(`"draft"`, ""), beamEntry("outer", ""), beamEntry("inner", "outer"), taskEntry("t", "null", `,"project":"inner"`),
		}, write: actionUpsert(map[string]any{"depends_on": []string{"t"}}), refusal: `name "outer" in depends_on`},
		{name: "a merge that moves a wait inside a beam is refused naming the beam", seed: []string{
			actionEntry(`"draft"`, `,"depends_on":["t"]`), taskEntry("t", "null", ""), beamEntry("outer", ""), taskEntry("u", "null", `,"project":"outer"`),
		}, write: func(b *boardengine.Board) error {
			_, _, err := b.MergeTasks([]string{"t"}, map[string]any{"slug": "u"}, nil)
			return err
		}, refusal: `name "outer" in depends_on`},
		{name: "a closing dossier moves no wait inside a beam", seed: []string{
			actionEntry(`"draft"`, `,"depends_on":["d"]`), beamEntry("outer", ""), taskEntry("t", "null", `,"project":"outer"`),
			`{"id":902,"slug":"d","title":"D","kind":"note","labels":["dossier"],"issues":[]}`,
		}, write: func(b *boardengine.Board) error {
			_, err := b.UpsertTask(map[string]any{"slug": "t", "dossiers": []string{"d"}})
			return err
		}, refusal: `name "outer" in depends_on`},
		{name: "a wait on the outermost beam is accepted", seed: []string{actionEntry(`"draft"`, ""), beamEntry("outer", "")},
			write: actionUpsert(map[string]any{"depends_on": []string{"outer"}}), status: "draft", script: "deploy"},
		{name: "a front task that waits on an open action is refused", seed: []string{actionEntry(`"draft"`, "")}, write: func(b *boardengine.Board) error {
			_, err := b.FileFrontTask(map[string]any{"slug": "f", "title": "F", "kind": "task", "labels": bugLabels, "depends_on": []string{"a"}}, "")
			return err
		}, refusal: "every open front task"},
		{name: "an action a front task waits on is refused", seed: []string{taskEntry("t", `"draft"`, `,"front":true,"depends_on":["b"]`), taskEntry("b", "null", "")}, write: func(b *boardengine.Board) error {
			if err := actionUpsert(map[string]any{"kind": "action", "script": "deploy"})(b); err != nil {
				return err
			}
			_, err := b.SetDeps("b", []string{"a"})
			return err
		}, refusal: "every open front task"},
	}
}

// actionHoldRows returns the rows on the tasks whose landing an action holds.
func actionHoldRows() []actionRow {
	const stamped = `,"operator_release":"deploy"`
	const holding = `,"holds":["t"]`
	hold := actionUpsert(map[string]any{"holds": []string{"t"}})
	open := taskEntry("t", "null", "")
	return []actionRow{
		{name: "an open task is held", seed: []string{actionEntry(`"draft"`, ""), open}, write: hold, status: "draft", script: "deploy", holds: "t"},
		{name: "a script without holds_landings holds none", seed: []string{publishEntry(`"draft"`, ""), open}, write: hold, refusal: "action.scripts.publish.holds_landings"},
		{name: "a holding action takes no script without holds_landings", seed: []string{actionEntry(`"draft"`, holding), open},
			write: actionUpsert(map[string]any{"script": "publish"}), refusal: "action.scripts.publish.holds_landings"},
		{name: "a front task is not held", seed: []string{actionEntry(`"draft"`, ""), taskEntry("t", "null", `,"front":true`)}, write: hold, refusal: "front task"},
		{name: "a done task is not held", seed: []string{actionEntry(`"draft"`, ""), taskEntry("t", `"done"`, "")}, write: hold, refusal: "no open task"},
		{name: "a slug the board lacks is not held", seed: []string{actionEntry(`"draft"`, "")}, write: hold, refusal: "dangling hold"},
		{name: "a hold on a note is refused", seed: []string{open}, write: actionUpsert(map[string]any{"labels": bugLabels, "holds": []string{"t"}}), refusal: "only an action holds landings"},
		{name: "a hold that landed stays listed unjudged", seed: []string{actionEntry(`"draft"`, holding), taskEntry("t", `"done"`, "")},
			write: actionUpsert(map[string]any{"title": "New"}), status: "draft", script: "deploy", holds: "t"},
		{name: "a wait on a held task is refused", seed: []string{actionEntry(`"draft"`, holding), open},
			write: actionUpsert(map[string]any{"depends_on": []string{"t"}}), refusal: "take the task out of holds"},
		{name: "a wait on the project of a held task is refused", seed: []string{
			actionEntry(`"draft"`, `,"depends_on":["p"]`), taskEntry("t", "null", `,"project":"p"`),
			`{"id":900,"slug":"p","title":"P","kind":"project","labels":["bug"],"issues":[]}`,
		}, write: hold, refusal: "take the task out of holds"},
		{name: "a front task that waits on a held task is refused", seed: []string{actionEntry(`"draft"`, holding), open}, write: func(b *boardengine.Board) error {
			_, err := b.FileFrontTask(map[string]any{"slug": "f", "title": "F", "kind": "task", "labels": bugLabels, "depends_on": []string{"t"}}, "")
			return err
		}, refusal: "take the held task out of holds"},
		{name: "an orch's change of the holds voids the release", seed: []string{actionEntry("null", stamped), open}, strand: actionOrch, write: hold, status: "draft", script: "deploy", holds: "t"},
		{name: "a prune strips a landed hold and keeps the release", seed: []string{actionEntry("null", stamped+holding), taskEntry("t", `"done"`, "")}, strand: actionOrch, write: func(b *boardengine.Board) error {
			_, err := b.Prune(true)
			return err
		}, stamp: "deploy", script: "deploy"},
		{name: "a renamed held task stays held under a running action", seed: []string{actionEntry(`"running"`, stamped+holding), open}, strand: actionOrch, write: func(b *boardengine.Board) error {
			_, err := b.Rename("t", "renamed")
			return err
		}, status: "running", stamp: "deploy", script: "deploy", holds: "renamed"},
		{name: "a run agent's merge of a held task moves the hold of a running action and keeps the release", seed: []string{
			actionEntry(`"running"`, stamped+holding), open, taskEntry("u", "null", ""),
		}, strand: actionRunAgent, write: mergeHeldInto("u"), status: "running", stamp: "deploy", script: "deploy", holds: "u"},
		{name: "a merge of a held task into a note is refused", seed: []string{
			actionEntry(`"draft"`, holding), open, `{"id":901,"slug":"n","title":"N","kind":"note","labels":["bug"],"issues":[]}`,
		}, write: mergeHeldInto("n"), refusal: `action "a" holds the landing of "t"`},
		{name: "running refuses a hold", seed: []string{actionEntry(`"running"`, ""), open}, write: hold, refusal: "is running"},
		{name: "done refuses a hold", seed: []string{actionEntry(`"done"`, ""), open}, write: hold, refusal: "is done"},
	}
}

// actionRunRows returns the rows on the writes of an action's own run, made from a session that may write no action.
func actionRunRows() []actionRow {
	stamped := `,"operator_release":"deploy"`
	running := `,"action_run":"r1","action_machine":"m"`
	start := func(b *boardengine.Board) error {
		_, _, err := b.StartNextAction("r1", "m")
		return err
	}
	settle := func(runID string, outcome boardengine.ActionOutcome) func(b *boardengine.Board) error {
		return func(b *boardengine.Board) error {
			_, err := b.SettleAction("a", runID, outcome)
			return err
		}
	}
	rows := []actionRow{
		{name: "a ready action starts", seed: []string{publishEntry("null", "")}, write: start, status: "running", script: "publish", run: "r1"},
		{name: "a stamped operator script starts and keeps its stamp and its runner deaths", seed: []string{actionEntry("null", stamped+`,"action_runner_deaths":2`)},
			write: start, status: "running", stamp: "deploy", script: "deploy", run: "r1", deaths: 2},
		{name: "an operator script with no stamp becomes a draft", seed: []string{actionEntry("null", "")}, write: start, status: "draft", script: "deploy"},
		{name: "a script that left the config fails", seed: []string{strings.Replace(actionEntry("null", ""), `"deploy"`, `"gone"`, 1)}, write: start, status: "failed", script: "gone", failure: `no longer names the script "gone"`},
		{name: "the action released first starts", seed: []string{
			otherActionEntry("null", stamped+`,"released":"2026-01-02T00:00:00Z"`), actionEntry("null", stamped+`,"released":"2026-01-01T00:00:00Z"`),
		}, write: start, status: "running", stamp: "deploy", script: "deploy", run: "r1"},
		{name: "an open wait holds the start", seed: []string{publishEntry("null", `,"depends_on":["t"]`), taskEntry("t", "null", "")}, write: start, script: "publish"},
		{name: "a park holds the start", seed: []string{publishEntry("null", `,"parked":"later"`)}, write: start, script: "publish"},
		{name: "a running action holds the start", seed: []string{publishEntry("null", ""), otherActionEntry(`"running"`, "")}, write: start, script: "publish"},
		{name: "a script whose success is recorded still holds the next start", seed: []string{actionEntry(`"running"`, stamped+running), otherActionEntry("null", stamped)},
			write: func(b *boardengine.Board) error {
				if recorded, err := b.RecordActionSuccess("a", "r1", "c1"); err != nil || !recorded {
					return fmt.Errorf("RecordActionSuccess = %t, %w; want it recorded", recorded, err)
				}
				if started, written, err := b.StartNextAction("r2", "m"); err != nil || written {
					return fmt.Errorf("StartNextAction started %q, %w; want no start", started.Slug, err)
				}
				return nil
			}, status: "running", stamp: "deploy", script: "deploy", run: "r1", commit: "c1"},
		{name: "a run settles done with its commit", seed: []string{actionEntry(`"running"`, stamped+running)},
			write: settle("r1", boardengine.ActionOutcome{Status: "done", Commit: "c1"}), status: "done", stamp: "deploy", script: "deploy", run: "r1", commit: "c1"},
		{name: "a run settles failed with its reason", seed: []string{actionEntry(`"running"`, stamped+running)},
			write: settle("r1", boardengine.ActionOutcome{Status: "failed", Failure: "exit code 3"}), status: "failed", stamp: "deploy", script: "deploy", run: "r1", failure: "exit code 3"},
		{name: "a run that never started its script leaves a parked action released", seed: []string{actionEntry(`"running"`, stamped+running+`,"parked":"later"`)},
			write: settle("r1", boardengine.ActionOutcome{RunnerDeaths: 1}), stamp: "deploy", script: "deploy", deaths: 1},
		{name: "another run settles nothing", seed: []string{actionEntry(`"running"`, stamped+running)},
			write: settle("r0", boardengine.ActionOutcome{Status: "done"}), status: "running", stamp: "deploy", script: "deploy", run: "r1"},
	}
	for i := range rows {
		rows[i].strand = actionRunAgent
	}
	return rows
}

// checkActionRender requires a released action in the Actions section of README.md and of the page's data,
// and a parked draft one whose title leads with both marks.
// It also requires the layers of the action and of the tasks that wait on it or are held by it.
// Then it requires an action whose script has succeeded to show as done while the task after it still waits.
// Last, it requires an action settled as done with a failure to keep its row.
func checkActionRender(t *testing.T, _ *boardengine.Board, _ string) {
	b, boardPath := newActionBoard(t, "",
		actionEntry(`"draft"`, `,"depends_on":["first"],"holds":["held"]`), taskEntry("first", "null", `,"handle":"T1"`),
		taskEntry("next", "null", `,"handle":"T2","depends_on":["a"]`), taskEntry("held", "null", `,"handle":"T3"`),
		otherActionEntry(`"draft"`, `,"parked":"later"`))
	if err := b.SetStatus("a", nil); err != nil {
		t.Fatalf("SetStatus(a, nil) error = %v; want nil", err)
	}
	readme, err := os.ReadFile(filepath.Join(boardPath, "Home.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## Actions (2)", "| A1 | **Ship it** | `a` | `deploy` | T1 | T3 (held)<br>T2 | released |", "| A2 | `draft` `parked` **Ship it**", "entries under no project](project-root.md) (3)"} {
		if !strings.Contains(string(readme), want) {
			t.Errorf("Home.md lacks %q:\n%s", want, readme)
		}
	}
	data, err := os.ReadFile(filepath.Join(boardPath, "board-data.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"section":"Actions"`, `"waited_on_by":["T3 (held)","T2"]`, `"script":"deploy"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("board-data.js lacks %q", want)
		}
	}
	listed, err := b.ListTasksBrief(nil)
	if err != nil {
		t.Fatal(err)
	}
	layers := map[string]string{}
	for _, entry := range listed {
		layers[entry.Slug] = entry.Layer
	}
	if layers["first"] != "Ready" || layers["a"] != "Action" || layers["next"] != "B" || layers["held"] != "Ready" {
		t.Errorf("layers = %v; want first and held Ready, a Action, next B", layers)
	}

	b, boardPath = newActionBoard(t, "", actionEntry(`"running"`, `,"action_run":"r1","action_machine":"m"`), taskEntry("next", "null", `,"handle":"T2","depends_on":["a"]`))
	if _, err := b.RecordActionSuccess("a", "r1", "c1"); err != nil {
		t.Fatalf("RecordActionSuccess error = %v; want nil", err)
	}
	if readme, err = os.ReadFile(filepath.Join(boardPath, "Home.md")); err != nil {
		t.Fatal(err)
	}
	if want := "| T2 | done<br>commit c1 · succeeded "; !strings.Contains(string(readme), want) {
		t.Errorf("Home.md lacks %q:\n%s", want, readme)
	}
	if listed, err = b.ListTasksBrief(nil); err != nil {
		t.Fatal(err)
	}
	for _, entry := range listed {
		if entry.Slug == "a" && (entry.Status == nil || *entry.Status != "done") {
			t.Errorf("listed status of the succeeded action = %v; want done", entry.Status)
		}
		if entry.Slug == "next" && !slices.Equal(entry.Pending, []string{"a"}) {
			t.Errorf("the task after the succeeded action waits on %v; want [a]", entry.Pending)
		}
	}
	outcome := boardengine.ActionOutcome{Status: boardengine.StatusDone, Commit: "c1", Failure: "the dobby did not move"}
	if _, err := b.SettleAction("a", "r1", outcome); err != nil {
		t.Fatalf("SettleAction error = %v; want nil", err)
	}
	if readme, err = os.ReadFile(filepath.Join(boardPath, "Home.md")); err != nil {
		t.Fatal(err)
	}
	// The empty cell ahead of the status says that nothing waits on the done action.
	for _, want := range []string{"|  | done<br>commit c1 · settled ", outcome.Failure} {
		if !strings.Contains(string(readme), want) {
			t.Errorf("Home.md lacks %q:\n%s", want, readme)
		}
	}
}
