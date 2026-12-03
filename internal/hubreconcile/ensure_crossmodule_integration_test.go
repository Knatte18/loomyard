// ensure_crossmodule_integration_test.go covers the walk's move of keys between config modules.
// It runs against a real hubforge hub.

package hubreconcile_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// yamlValueAt returns the value at the dotted path of a YAML document, and whether the document holds one.
func yamlValueAt(t *testing.T, document []byte, path string) (any, bool) {
	t.Helper()

	var value any
	if err := yaml.Unmarshal(document, &value); err != nil {
		t.Fatalf("parse %q: %v", document, err)
	}
	for _, step := range strings.Split(path, ".") {
		mapping, isMapping := value.(map[string]any)
		if !isMapping {
			return nil, false
		}
		var held bool
		if value, held = mapping[step]; !held {
			return nil, false
		}
	}
	return value, true
}

// TestEnsure_MovesKeysAcrossModules walks a hub holding every old place of a key that moved between modules.
// The walk moves each value to its new module.
// It does so in the hub base files, the pair's tracked and local files, the board entry's run_settings and the profiles.
// It commits every file it created, rewrote or removed.
// The board's slack.yaml holds a value the reinterpretation leaves alone,
// so the walk marks it done and mails nothing of it.
// A second walk changes nothing, and a walk that fails after the pass restores every file the pass touched.
func TestEnsure_MovesKeysAcrossModules(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newStaleHub(t)
	geom := geometryOf(h)
	board := h.BoardDir()
	pair := h.PairCodeWorktree("pair-a")
	pairRecords := h.PairRecordsSibling("pair-a")
	gitkit.Git(t, board, "remote", "remove", "origin")

	hubTapestry := configengine.ConfigFile(board, "tapestry")
	hubLoom := configengine.ConfigFile(board, "loom")
	hubMotif := configengine.ConfigFile(board, "motif")
	hubJacquard := configengine.ConfigFile(board, "jacquard")
	gitkit.CommitFile(t, board, configengine.ConfigFileRel("tapestry"), "plan:\n  max_bounces: 2\n", "fixture: a hub tapestry file")
	gitkit.CommitFile(t, pairRecords, configengine.ConfigFileRel("tapestry"), "implementer: weaver\nplan_max_bounces: 3\n", "fixture: a pair tapestry file")
	gitkit.CommitFile(t, board, loomDefaultRel, "discussion:\n  reviewer_fan: full\n  max_bounces: 1\n", "fixture: a hub loom file holding only the discussion area")
	gitkit.CommitFile(t, board, configengine.ConfigFileRel("motif"), "discussion:\n  reviewer_fan: standard\n", "fixture: a hub motif file")
	gitkit.CommitFile(t, pairRecords, configengine.ConfigFileRel("loom"), "discussion: opus\ndiscussion_max_bounces: 2\ncode:\n  max_bounces: 4\n", "fixture: a pair loom file")
	const oldTapestryBlock = "    tapestry: {implementer: weaver}\n"
	const oldDiscussionBlock = "    loom: {discussion: {max_bounces: 1}}\n"
	gitkit.CommitFile(t, board, configengine.ConfigFileRel("profiles"),
		"light:\n  tapestry:\n"+oldTapestryBlock+oldDiscussionBlock+"  jacquard:\n"+oldTapestryBlock, "fixture: a profile holding old names")
	gitkit.CommitFile(t, board, "board.json", `{"version":1,"entries":[{"id":0,"slug":"rs","title":"RS","kind":"task","labels":["bug"],`+
		`"run_settings":{"tapestry":{"implementer":"weaver"},"loom":{"discussion":{"max_bounces":1}}}}]}`, "fixture: an entry with old cross-module run_settings")
	const slack = "remind_after_min: 5\n"
	gitkit.CommitFile(t, board, configengine.ConfigFileRel("slack"), slack, "fixture: slack.yaml holding a value the reinterpretation leaves alone")
	unmarkReinterpretation(t, board)

	writeLocal := func(module, content string) string {
		t.Helper()
		path := configengine.LocalFile(pair, module)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
		return path
	}
	const oldTapestryLocal = "plan:\n  timeout_min: 30\n"
	pairLoomLocal := writeLocal("loom", "discussion:\n  timeout_min: 30\n")
	pairTapestryLocal := writeLocal("tapestry", oldTapestryLocal)
	pairJacquardLocal := configengine.LocalFile(pair, "jacquard")

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	dirs := configengine.Dirs{Anchor: pair, Board: board}
	jacquard, err := configengine.Load(dirs, loomengine.TapestryConfigSpec())
	if err != nil {
		t.Fatalf("load jacquard: %v", err)
	}
	motif, err := configengine.Load(dirs, loomengine.MotifConfigSpec())
	if err != nil {
		t.Fatalf("load motif: %v", err)
	}
	for _, want := range []struct {
		document []byte
		path     string
		value    any
	}{
		{jacquard, "implementer", "weaver"},
		{jacquard, "plan.max_bounces", 3},
		{jacquard, "plan.timeout_min", 30},
		{motif, "discussion.model", "opus"},
		{motif, "discussion.max_bounces", 2},
		{motif, "discussion.timeout_min", 30},
	} {
		if got, found := yamlValueAt(t, want.document, want.path); !found || got != want.value {
			t.Errorf("the pair's %s = %v (found %v); want %v", want.path, got, found, want.value)
		}
	}
	hubMotifBytes, err := os.ReadFile(hubMotif)
	if err != nil {
		t.Fatalf("read the hub motif file: %v", err)
	}
	if got, _ := yamlValueAt(t, hubMotifBytes, "discussion.reviewer_fan"); got != "standard" {
		t.Errorf("hub motif.discussion.reviewer_fan = %v; want standard, the value already set", got)
	}
	if got, _ := yamlValueAt(t, hubMotifBytes, "discussion.max_bounces"); got != 1 {
		t.Errorf("hub motif.discussion.max_bounces = %v; want 1", got)
	}

	for _, gone := range []string{configengine.ConfigFile(pair, "tapestry"), pairTapestryLocal, pairLoomLocal} {
		if _, err := os.Stat(gone); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: stat error = %v; want the file removed", gone, err)
		}
	}
	if stub, err := os.ReadFile(hubTapestry); err != nil || !strings.Contains(string(stub), "jacquard.yaml") || strings.Contains(string(stub), "max_bounces") {
		t.Errorf("hub tapestry.yaml = %q, %v; want a stub naming jacquard.yaml and holding no key", stub, err)
	}
	if base, err := os.ReadFile(hubLoom); err != nil || string(base) != configengine.SparseBaseHeader {
		t.Errorf("hub loom.yaml = %q, %v; want the header-only base", base, err)
	}
	if kept, err := os.ReadFile(configengine.ConfigFile(pair, "loom")); err != nil || strings.Contains(string(kept), "discussion") || !strings.Contains(string(kept), "max_bounces: 4") {
		t.Errorf("pair loom.yaml = %q, %v; want code.max_bounces: 4 kept and no discussion key", kept, err)
	}

	profiles, err := os.ReadFile(configengine.ConfigFile(board, "profiles"))
	if err != nil {
		t.Fatalf("read the hub profiles: %v", err)
	}
	var parsedProfiles map[string]map[string]map[string]any
	if err := yaml.Unmarshal(profiles, &parsedProfiles); err != nil {
		t.Fatalf("parse the hub profiles: %v", err)
	}
	for recipe, block := range parsedProfiles["light"] {
		if _, found := block["tapestry"]; found {
			t.Errorf("light.%s holds a tapestry module after the walk", recipe)
		}
	}
	if _, found := parsedProfiles["light"]["tapestry"]["motif"]; !found {
		t.Errorf("light.tapestry holds no motif module; want its loom.discussion settings moved there")
	}
	if got := parsedProfiles["light"]["jacquard"]["jacquard"]; got == nil {
		t.Errorf("light.jacquard holds no jacquard module; want its tapestry settings moved there")
	}
	if _, found := parsedProfiles["light"]["jacquard"]["motif"]; found {
		t.Errorf("light.jacquard holds a motif module; want none, as the block held no discussion settings")
	}
	if settings := boardRunSettings(t, h); strings.Contains(settings, "tapestry") || strings.Contains(settings, `"loom"`) ||
		!strings.Contains(settings, `"jacquard":{"implementer":"weaver"}`) || !strings.Contains(settings, `"motif":{"discussion":{"max_bounces":1}}`) {
		t.Errorf("board run_settings = %s; want jacquard and motif module names only", settings)
	}

	mailed := strings.Join(orchMail.lines(board), "\n")
	for _, want := range []string{
		hubTapestry + " moved tapestry.plan.max_bounces to jacquard.plan.max_bounces",
		hubLoom + " dropped loom.discussion.reviewer_fan, since motif.discussion.reviewer_fan is set",
	} {
		if !strings.Contains(mailed, want) {
			t.Errorf("orch mail = %q; want a line holding %q", mailed, want)
		}
	}
	assertReinterpretationDone(t, board, slack)
	if slackLines := linesHolding(board, "slack.yaml"); len(slackLines) != 0 {
		t.Errorf("notices naming slack.yaml = %q; want none for a value the reinterpretation leaves alone", slackLines)
	}
	assertConfigDirClean(t, board)
	for _, dir := range []string{h.PrimeRecords(), pairRecords} {
		assertClean(t, dir)
	}
	if _, err := os.Stat(hubJacquard); err != nil {
		t.Errorf("hub jacquard.yaml: stat error = %v; want the file the pass created", err)
	}

	boardCommits, pairCommits := commitCount(t, board), commitCount(t, pairRecords)
	if err := os.Remove(geom.StampPath()); err != nil {
		t.Fatalf("remove the stamp: %v", err)
	}
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
	if got := commitCount(t, board); got != boardCommits {
		t.Errorf("board commits %d -> %d after the second walk; want none", boardCommits, got)
	}
	if got := commitCount(t, pairRecords); got != pairCommits {
		t.Errorf("pair commits %d -> %d after the second walk; want none", pairCommits, got)
	}

	// The first walk created the pair's jacquard.local.yaml, so remove it for the pass to create it afresh.
	// weaver is a per-worktree module the pass does not read.
	// Its broken file therefore fails the walk after the pass moved the local file.
	if err := os.Remove(pairJacquardLocal); err != nil {
		t.Fatalf("remove %s: %v", pairJacquardLocal, err)
	}
	writeLocal("tapestry", oldTapestryLocal)
	gitkit.CommitFile(t, pairRecords, configengine.ConfigFileRel("weaver"), "a: [unclosed\n", "fixture: broken weaver.yaml")
	if err := os.Remove(geom.StampPath()); err != nil {
		t.Fatalf("remove the stamp: %v", err)
	}
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err == nil {
		t.Fatal("Ensure over a broken pair config = nil; want the walk to fail")
	}
	if got, err := os.ReadFile(pairTapestryLocal); err != nil || string(got) != oldTapestryLocal {
		t.Errorf("%s = %q, %v after the failed walk; want its bytes back", pairTapestryLocal, got, err)
	}
	if _, err := os.Stat(pairJacquardLocal); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s: stat error = %v after the failed walk; want the file the pass created removed", pairJacquardLocal, err)
	}
}
