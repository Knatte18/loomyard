// smoke_recordseedresume_test.go holds the flow scenarios that follow the ways forward of a run Stuck at Record-Seed.
// Each runs on a pair of the flow hub, with a working reed config and a real tmux server,
// so the driver the verbs put to work runs Discussion-Write against the providerless shuttle config.

package loomcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
)

// discussionRowPatience bounds the wait for a driver to show Discussion-Write running.
const discussionRowPatience = 30 * time.Second

// holdDiscussionWriteRunning writes loc's local config layers so Discussion-Write stays running while the test reads it.
// The providerless launch fails only when shuttle's startup window closes,
// so a long window keeps the row in flight until the run's own discussion deadline.
// The tackler and the arbiter are turned off, so the halt that follows spawns no agent.
func holdDiscussionWriteRunning(t *testing.T, loc *lymcwd.Location) {
	t.Helper()
	for module, content := range map[string]string{
		"shuttle": "startup_timeout_s: 600\n",
		"shed":    "tackler_max_spawns: 0\narbiter_max_spawns: 0\n",
	} {
		path := configengine.LocalFile(loc.AnchorPath(), module)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create the %s local layer directory: %v", module, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write the %s local layer: %v", module, err)
		}
	}
}

// reseedAsTapestry replaces loc's seed with a go-driven tapestry seed.
// It does what an operator does to re-seed a pair batten did not make.
func reseedAsTapestry(t *testing.T, loc *lymcwd.Location) {
	t.Helper()
	if err := os.Remove(shedrun.SeedFile(loc, shedrun.SelfRunID)); err != nil {
		t.Fatalf("remove the seed: %v", err)
	}
	seedGoRun(t, loc, shedrun.RecipeTapestry)
}

// recordSeedWayForward is one way forward of a run Stuck at Record-Seed.
type recordSeedWayForward struct {
	// slug is the pair's run slug.
	slug string
	// recipe is the recipe the run is seeded with when it goes Stuck.
	recipe string
	// reseed, when set, changes the seed before the goto.
	reseed func(t *testing.T, loc *lymcwd.Location)
	// beforeResume are the loom verbs run between the goto and the resume.
	beforeResume []string
	// wantResumeMessage is the message of the resume's success envelope.
	wantResumeMessage string
}

// follow runs the way forward to its last verb: the run is moved onto Discussion-Write with goto and resumed.
// The run ends with Discussion-Write running.
func (w recordSeedWayForward) follow(t *testing.T, exe string, loc *lymcwd.Location, worktree string) {
	// The Discussion-Write launch runs on auto and fails at once with no logged-in account,
	// so the verbs run in a home that holds one, never the home of the machine running the test.
	// The home is made before the teardown is registered,
	// so its removal runs after the teardown stops the processes writing there.
	verbEnv := flowVerbEnv(t)
	registerPairTeardown(t, loc, worktree)
	holdDiscussionWriteRunning(t, loc)
	plantStuckAtRecordSeed(t, loc, w.slug, seedGoRun(t, loc, w.recipe))
	if w.reseed != nil {
		w.reseed(t, loc)
	}
	// runVerb returns stdout alone, where the verb prints its envelope.
	// A verb may log a warning to stderr, such as a pane it could not give a memory cap.
	// Stderr therefore reaches only the failure messages.
	runVerb := func(args ...string) (stdout, stderr string, code int) {
		t.Helper()
		stdout, stderr, code, err := lymbin.RunWithEnvSplit(exe, worktree, verbEnv, lymVerbTimeout, args...)
		if err != nil {
			t.Fatalf("lym %s: %v; stdout: %s; stderr: %s", strings.Join(args, " "), err, stdout, stderr)
		}
		return stdout, stderr, code
	}

	if stdout, stderr, code := runVerb("loom", "goto", "--to", loomshed.NameDiscussionWrite); code != 0 {
		t.Fatalf("lym loom goto --to %s exit = %d; want 0; stdout: %s; stderr: %s", loomshed.NameDiscussionWrite, code, stdout, stderr)
	}
	for _, verb := range w.beforeResume {
		if stdout, stderr, code := runVerb("loom", verb); code != 0 {
			t.Fatalf("lym loom %s exit = %d; want 0; stdout: %s; stderr: %s", verb, code, stdout, stderr)
		}
		// The driver the verb spawned enters the row first, so the resume finds a running run.
		waitForCurrentProducer(t, loc, loomshed.NameDiscussionWrite, discussionRowPatience)
	}
	stdout, stderr, code := runVerb("loom", "resume")

	if code != 0 {
		t.Fatalf("lym loom resume exit = %d; want 0; stdout: %s; stderr: %s", code, stdout, stderr)
	}
	if got := decodeEnvelope(t, []byte(stdout))["message"]; got != w.wantResumeMessage {
		t.Errorf("lym loom resume message = %q; want %q; stderr: %s", got, w.wantResumeMessage, stderr)
	}
	waitForCurrentProducer(t, loc, loomshed.NameDiscussionWrite, discussionRowPatience)
}

// runRecordSeedResume follows the way forward of a tapestry run Stuck at Record-Seed.
// The resume spawns the driver.
func runRecordSeedResume(t *testing.T, exe string, loc *lymcwd.Location, worktree string) {
	recordSeedWayForward{
		slug:              flowRecordSeedSlug,
		recipe:            shedrun.RecipeTapestry,
		wantResumeMessage: "a Go driver was spawned",
	}.follow(t, exe, loc, worktree)
}

// runReseededArrasResume follows the way forward of an arras run Stuck at Record-Seed in a pair batten did not make.
// The run is re-seeded as tapestry and started, which puts the driver to work on Discussion-Write,
// so the resume is a no-op success over a running run.
func runReseededArrasResume(t *testing.T, exe string, loc *lymcwd.Location, worktree string) {
	recordSeedWayForward{
		slug:              flowRecordSeedArrasSlug,
		recipe:            shedrun.RecipeArras,
		reseed:            reseedAsTapestry,
		beforeResume:      []string{"start"},
		wantResumeMessage: "the run is already running",
	}.follow(t, exe, loc, worktree)
}
