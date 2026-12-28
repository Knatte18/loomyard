// filehindsight_integration_test.go tests `lym hindsight` on a hub:
// its refusals, and the filing and release of the task with the shipped stencil filled.

package hindsightcli_test

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/audittask"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hindsightcli"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHindsight_FilesAndReleasesTheTaskOfAStretch(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
	prime := h.PrimeWorktree()
	// The hub's own board vocabulary lists the task's type label.
	boltDir := fabriclayout.BoltDir(h.Path)
	filekit.Write(t, configengine.ConfigFile(boltDir, "board"), "types: [bug, "+audittask.Label+"]\n")
	if _, _, err := fabricengine.NewBolt(boltDir).Commit("test: the board vocabulary", fabricengine.SyncOptions{SkipPush: true}); err != nil {
		t.Fatalf("commit the board vocabulary: %v", err)
	}
	stencilkit.SeedInto(t, fabriclayout.StencilsDir(h.Path))
	if gitkit.GitStatusPorcelain(t, h.BoardDir()) != "" {
		gitkit.Git(t, h.BoardDir(), "add", "-A")
		gitkit.Git(t, h.BoardDir(), "commit", "-m", "board: seed the stencils")
	}

	run := func(cwd string, args ...string) (string, int) {
		var out bytes.Buffer
		code := clihelp.ExecuteIn(hindsightcli.Command(), cwd, &out, args)
		return out.String(), code
	}
	stretch := []string{"--since", "2026-11-16T08:00:00+01:00", "--until", "2026-11-16T14:00:00Z"}
	const slug = "hindsight-20261116-140000"

	requireRefused := func(cwd, want string, args ...string) {
		t.Helper()
		out, code := run(cwd, args...)
		if code != 1 {
			t.Errorf("hindsight %v from %s: exit %d, output %s; want a refusal with exit 1", args, cwd, code, out)
		}
		envelope.RequireErr(t, out, want)
	}
	requireRefused(prime, "--since is needed")
	requireRefused(h.PairCodeWorktree(hubforge.TemplatePairSlug), "prime worktree only", stretch...)

	out, code := run(prime, stretch...)
	filed := envelope.RequireOK(t, out)
	if code != 0 {
		t.Fatalf("hindsight: exit %d, output %s", code, out)
	}
	reportDir := "docs/research/hindsight/" + slug
	for key, want := range map[string]string{"slug": slug, "from": "2026-11-16T07:00:00Z", "until": "2026-11-16T14:00:00Z", "report_dir": reportDir} {
		if filed.Raw[key] != want {
			t.Errorf("envelope %s = %v; want %s", key, filed.Raw[key], want)
		}
	}

	tasks, err := boardengine.ReadTasks(h.BoardDir())
	if err != nil {
		t.Fatalf("read the board: %v", err)
	}
	at := slices.IndexFunc(tasks, func(task boardengine.Task) bool { return task.Slug == slug })
	if at < 0 {
		t.Fatalf("the board holds no entry %s: %+v", slug, tasks)
	}
	task := tasks[at]
	if task.Status != nil {
		t.Errorf("task status = %q; want it released, a null status", *task.Status)
	}
	if task.Recipe != shedrun.RecipeDarn || task.Profile != audittask.Profile || !reflect.DeepEqual(task.Labels, []string{audittask.Label}) {
		t.Errorf("task recipe, profile, labels = %q, %q, %v; want a darn task on the %s profile labelled %s",
			task.Recipe, task.Profile, task.Labels, audittask.Profile, audittask.Label)
	}
	for _, want := range []string{"lym report stretch --since 2026-11-16T07:00:00Z --until 2026-11-16T14:00:00Z ", reportDir + "/report.md"} {
		if !strings.Contains(task.Body, want) {
			t.Errorf("task body lacks %q:\n%s", want, task.Body)
		}
	}
	if strings.Contains(task.Body, "{{") {
		t.Errorf("task body left a marker unfilled:\n%s", task.Body)
	}

	requireRefused(prime, "already holds an entry "+slug, stretch...)
}
