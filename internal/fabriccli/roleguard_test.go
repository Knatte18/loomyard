// roleguard_test.go pins the sandboxed-role guard of the fabric command tree:
// which subcommands a task-session role may run.
// It also pins which verbs refuse inside a tent.
// It also pins which strand names the guard lets through.
// It pins which directories a task role may run a mutating verb in.
// It pins which bench pairs a research or driver run's darn writer may add, remove and push.
// It drives the built command tree against directories that hold no hub.
// A passing verb stops at its own worktree-resolution error and spawns nothing.

package fabriccli_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weftname"
	"github.com/spf13/cobra"
)

// guardVerb is a registered fabric subcommand, the arguments that satisfy its arity and whether the guard classes it a reader.
type guardVerb struct {
	args   []string
	reader bool
}

// guardVerbs pins every registered subcommand: a verb added later fails the walk until it is classified here.
var guardVerbs = map[string]guardVerb{
	"list":      {args: []string{"list"}, reader: true},
	"pairs":     {args: []string{"pairs"}, reader: true},
	"status":    {args: []string{"status"}, reader: true},
	"diff":      {args: []string{"diff", "abc"}, reader: true},
	"shortname": {args: []string{"shortname"}, reader: true},
	"prune":     {args: []string{"prune"}, reader: true},
	"cleanup":   {args: []string{"cleanup"}, reader: true},
	"clone":     {args: []string{"clone", "https://example.invalid/w"}},
	"add":       {args: []string{"add", "slug"}},
	"remove":    {args: []string{"remove", "slug"}},
	// The hidden teardown child passes by name, since it inherits the removal's strand name; the walk counts it a reader.
	"remote-teardown": {args: []string{"remote-teardown"}, reader: true},
	"checkout":        {args: []string{"checkout"}},
	"reconcile":       {args: []string{"reconcile"}},
	"anchor":          {args: []string{"anchor"}},
	"unwire":          {args: []string{"unwire"}},
	"commit":          {args: []string{"commit"}},
	"push":            {args: []string{"push"}},
	"pull":            {args: []string{"pull"}},
	"sync":            {args: []string{"sync"}},
	"merge":           {args: []string{"merge", "branch"}},
	"merge-in":        {args: []string{"merge-in", "branch"}},
	"merge-stage":     {args: []string{"merge-stage", "path"}},
}

// refusalMarker is the text every guard refusal carries.
const refusalMarker = "from the task session"

// runUnderParent mounts the fabric command under a bare parent as main.go does and runs args from an empty directory.
func runUnderParent(t *testing.T, args ...string) (code int, out string) {
	t.Helper()
	return runUnderParentIn(t, t.TempDir(), args...)
}

// runUnderParentIn mounts the fabric command under a bare parent as main.go does and runs args from dir.
func runUnderParentIn(t *testing.T, dir string, args ...string) (code int, out string) {
	t.Helper()
	root := &cobra.Command{Use: "lym"}
	root.AddCommand(fabriccli.Command())
	var buf bytes.Buffer
	code = clihelp.ExecuteIn(root, dir, &buf, append([]string{"fabric"}, args...))
	return code, buf.String()
}

// fakeWorktree makes a directory named name under parent that resolves as a worktree root:
// its `.git` holds HEAD, objects and refs, written with no git process.
func fakeWorktree(t *testing.T, parent, name string) string {
	t.Helper()
	worktree := filepath.Join(parent, name)
	for _, dir := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(worktree, ".git", dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(worktree, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return worktree
}

// sandboxHubDir makes a hub directory under the sandbox root of worktree and returns it as written through the worktree.
// The worktree's `.lym` is a directory link into its records sibling, as fabric wires it,
// so the directory itself lives under the sibling.
func sandboxHubDir(t *testing.T, worktree string) string {
	t.Helper()
	sibling := worktree + weftname.Suffix
	if err := os.MkdirAll(filepath.Join(sibling, lymdirs.DotLymDirName, lymdirs.HardenSandboxDirName, "hub-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(worktree, lymdirs.DotLymDirName)
	if _, err := os.Lstat(link); err != nil {
		if err := fslink.CreateDirLink(link, filepath.Join(sibling, lymdirs.DotLymDirName)); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(link, lymdirs.HardenSandboxDirName, "hub-1")
}

// recordShortname writes the repo shortname record of the hub directory hub.
func recordShortname(t *testing.T, hub, shortname string) {
	t.Helper()
	boltDir := fabriclayout.BoltDir(hub)
	if err := os.MkdirAll(boltDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(boltDir, fabriclayout.ShortnameFileName), []byte(shortname+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// linkTo makes a directory link in a new temp directory that points at target, and returns the link.
func linkTo(t *testing.T, target string) string {
	t.Helper()
	link := filepath.Join(t.TempDir(), "link")
	if err := fslink.CreateDirLink(link, target); err != nil {
		t.Fatal(err)
	}
	return link
}

// benchTaskWorktree makes a hub whose recorded shortname is ly and returns its worktree slug.
// The worktree holds a run identity record naming recipe and profile, and none when recipe is empty.
func benchTaskWorktree(t *testing.T, recipe, profile string) string {
	t.Helper()
	hub := t.TempDir()
	recordShortname(t, hub, "ly")
	worktree := fakeWorktree(t, hub, "slug")
	if recipe == "" {
		return worktree
	}
	location, err := lymcwd.ResolveWorktree(worktree)
	if err != nil {
		t.Fatalf("resolve the task worktree: %v", err)
	}
	if err := shedrun.WriteRunUsage(shedrun.UsageDir(location), shedrun.RunUsageRecord{Recipe: recipe, Profile: profile}); err != nil {
		t.Fatalf("write the run identity record: %v", err)
	}
	return worktree
}

// TestSandboxedRoleGuard sets the strand-name environment variable with t.Setenv.
// That variable is process-global, so the test cannot call t.Parallel.
func TestSandboxedRoleGuard(t *testing.T) {
	tiergate.Require(t, 0)
	const (
		webster  = "ly:slug:webster"
		recovery = "ly:slug:recovery"
		conflict = "ly:slug:conflict"
	)
	// passingNames are the strand names the guard lets run every verb.
	passingNames := []string{"ly:slug:driver", "ly:slug:driver-2", "ly:slug:orch", "ly:orch", "ly:slug", "not a name", ""}

	t.Run("every subcommand is a pinned reader or refused, and --help always passes", func(t *testing.T) {
		t.Setenv(agentname.StrandNameEnv, webster)

		for _, sub := range fabriccli.Command().Commands() {
			if name := sub.Name(); name == "help" || name == "completion" {
				continue
			}
			verb, ok := guardVerbs[sub.Name()]
			if !ok {
				t.Errorf("subcommand %q is not pinned in guardVerbs; classify it as a reader or refused", sub.Name())
				continue
			}
			code, out := runUnderParent(t, verb.args...)
			if verb.reader == strings.Contains(out, refusalMarker) {
				t.Errorf("%s under %s: guard refused = %v; want %v; output: %s", sub.Name(), webster, !verb.reader, !verb.reader, out)
			}
			if !verb.reader && code != 1 {
				t.Errorf("%s under %s = %d; want exit 1", sub.Name(), webster, code)
			}
			if _, helpOut := runUnderParent(t, append([]string{sub.Name()}, "--help")...); strings.Contains(helpOut, refusalMarker) {
				t.Errorf("%s --help under %s was refused: %s", sub.Name(), webster, helpOut)
			}
		}
		for name := range guardVerbs {
			if _, _, err := fabriccli.Command().Find([]string{name}); err != nil {
				t.Errorf("guardVerbs pins %q, which is not a registered subcommand: %v", name, err)
			}
		}
	})

	t.Run("every fabric reader verb is a guard reader", func(t *testing.T) {
		for _, name := range fabriclayout.FabricReaderVerbs() {
			if verb, ok := guardVerbs[name]; !ok || !verb.reader {
				t.Errorf("fabricengine reader verb %q is not a guard reader", name)
			}
		}
	})

	t.Run("add clone push and sync refuse under task roles and run on otherwise", func(t *testing.T) {
		for _, verb := range []string{"add", "clone", "push", "sync"} {
			for _, strand := range []string{webster, recovery, conflict} {
				t.Setenv(agentname.StrandNameEnv, strand)
				code, out := runUnderParent(t, guardVerbs[verb].args...)
				if code != 1 || !strings.Contains(out, refusalMarker) {
					t.Errorf("%s under %s = %d, output %s; want a guard refusal", verb, strand, code, out)
				}
				if verb == "add" && strand == webster {
					for _, want := range []string{"hubforge", "status: FAILED", "`lym harden sandbox new` under "} {
						if !strings.Contains(out, want) {
							t.Errorf("add refusal under %s lacks %q: %s", strand, want, out)
						}
					}
				}
			}
			for _, strand := range passingNames {
				t.Setenv(agentname.StrandNameEnv, strand)
				if _, out := runUnderParent(t, guardVerbs[verb].args...); strings.Contains(out, refusalMarker) {
					t.Errorf("%s under %q was refused: %s", verb, strand, out)
				}
			}
		}
	})

	t.Run("reader forms and add --help pass under every name", func(t *testing.T) {
		for _, strand := range append([]string{webster, recovery, conflict}, passingNames...) {
			t.Setenv(agentname.StrandNameEnv, strand)
			for _, args := range [][]string{{"list"}, {"pairs"}, {"shortname"}, {"prune"}, {"cleanup"}, {"add", "--help"}} {
				if _, out := runUnderParent(t, args...); strings.Contains(out, refusalMarker) {
					t.Errorf("%v under %q was refused: %s", args, strand, out)
				}
			}
		}
	})

	t.Run("a mutating form of a reader verb refuses under a task role", func(t *testing.T) {
		t.Setenv(agentname.StrandNameEnv, webster)
		for _, args := range [][]string{{"prune", "--apply"}, {"cleanup", "--apply"}, {"shortname", "xy"}} {
			if code, out := runUnderParent(t, args...); code != 1 || !strings.Contains(out, refusalMarker) {
				t.Errorf("%v under %s = %d, output %s; want a guard refusal", args, webster, code, out)
			}
		}
	})

	t.Run("inside a tent the code store's writing verbs refuse under every name", func(t *testing.T) {
		const orch, darn = "ly:orch", "ly:slug:darn"
		const tentMarker = "where it would write the code store"
		code := fakeWorktree(t, t.TempDir(), "slug")
		sandbox := fakeWorktree(t, t.TempDir(), "slug")
		below := filepath.Join(code, "sub")
		if err := os.Mkdir(below, 0o755); err != nil {
			t.Fatal(err)
		}
		ref := filepath.Join(code, ".git", "refs", "main")
		const tip = "0123456789012345678901234567890123456789\n"
		if err := os.WriteFile(ref, []byte(tip), 0o644); err != nil {
			t.Fatal(err)
		}
		trace := filepath.Join(t.TempDir(), "trace")
		t.Setenv(tenting.InsideEnv, "1")
		t.Setenv(tenting.CodeStoreEnv, filepath.Join(code, ".git"))
		t.Setenv("GIT_TRACE2", trace)

		refused := []struct {
			strand, dir string
			args        []string
		}{
			{orch, code, []string{"remove", "slug"}},
			{orch, below, []string{"remove", "slug"}},
			{orch, code, []string{"add", "slug"}},
			{darn, code, []string{"add", "slug-b1"}},
			{orch, code, []string{"prune", "--apply"}},
			{orch, code, []string{"cleanup", "--remote"}},
			{orch, code, []string{"pull"}},
			{orch, code, []string{"push"}},
			{orch, code, []string{"sync"}},
			{orch, code, []string{"merge", "branch"}},
			{darn, code, []string{"merge-in", "main"}},
			{darn, code, []string{"merge-stage", "path"}},
			{darn, code, []string{"merge", "--continue"}},
			{darn, code, []string{"merge", "--abort"}},
		}
		for _, tt := range refused {
			t.Setenv(agentname.StrandNameEnv, tt.strand)
			exit, out := runUnderParentIn(t, tt.dir, tt.args...)
			if exit != 1 || !strings.Contains(out, tentMarker) || !strings.Contains(out, "host shell") {
				t.Errorf("%v under %s in %s = %d, output %s; want the tent's refusal naming the host shell", tt.args, tt.strand, tt.dir, exit, out)
			}
		}
		if _, err := os.Stat(trace); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("os.Stat(%s) = %v; want no git call traced by a refused verb", trace, err)
		}
		if got, err := os.ReadFile(ref); err != nil || string(got) != tip {
			t.Errorf("ref after the refusals = %q, %v; want it unchanged", got, err)
		}

		t.Setenv(agentname.StrandNameEnv, orch)
		passing := []struct {
			dir  string
			args []string
		}{
			{code, []string{"list"}},
			{code, []string{"status"}},
			{code, []string{"commit"}},
			{sandbox, []string{"remove", "slug"}},
		}
		for _, tt := range passing {
			if _, out := runUnderParentIn(t, tt.dir, tt.args...); strings.Contains(out, tentMarker) {
				t.Errorf("%v in %s was refused by the tent's guard: %s", tt.args, tt.dir, out)
			}
		}
	})

	t.Run("a merge task's writer runs the merge verbs and no other mutating form", func(t *testing.T) {
		mergeVerbs := [][]string{{"merge-in", "main"}, {"merge-stage", "path"}, {"merge", "--continue"}, {"merge", "--abort"}}
		refusedForms := [][]string{{"merge", "branch"}, {"push"}, {"commit"}}

		for _, strand := range []string{"ly:beam-merge-in:darn", "ly:beam-merge-in-2:darn"} {
			t.Setenv(agentname.StrandNameEnv, strand)
			for _, args := range mergeVerbs {
				if _, out := runUnderParent(t, args...); strings.Contains(out, refusalMarker) {
					t.Errorf("%v under %s was refused: %s", args, strand, out)
				}
			}
			for _, args := range refusedForms {
				if code, out := runUnderParent(t, args...); code != 1 || !strings.Contains(out, refusalMarker) {
					t.Errorf("%v under %s = %d, output %s; want a guard refusal", args, strand, code, out)
				}
			}
		}
		for _, strand := range []string{"ly:beam-task:darn", "ly:beam-merge-in:code-fix"} {
			t.Setenv(agentname.StrandNameEnv, strand)
			for _, args := range mergeVerbs {
				if code, out := runUnderParent(t, args...); code != 1 || !strings.Contains(out, refusalMarker) {
					t.Errorf("%v under %s = %d, output %s; want a guard refusal", args, strand, code, out)
				}
			}
		}
	})

	t.Run("a push's path flags pass only for the role's own pair or a pair under its own sandbox root", func(t *testing.T) {
		t.Setenv(agentname.StrandNameEnv, webster)
		hubs := t.TempDir()
		recordShortname(t, hubs, "ly")
		own := fakeWorktree(t, hubs, "slug")
		ownSandboxHub := sandboxHubDir(t, own)
		other := fakeWorktree(t, hubs, "other")
		otherHubs := t.TempDir()
		recordShortname(t, otherHubs, "zz")
		sameSlugInOtherHub := fakeWorktree(t, otherHubs, "slug")

		tests := []struct {
			name     string
			weftPath string
			warpPath string
			refused  bool
		}{
			{"OwnPair", own + weftname.Suffix, own, false},
			{"OwnRecordsSiblingAlone", own + weftname.Suffix, "", false},
			{"PairUnderOwnSandboxRoot", filepath.Join(ownSandboxHub, "t1"+weftname.Suffix), filepath.Join(ownSandboxHub, "t1"), false},
			{"AnotherWorktreesPair", other + weftname.Suffix, other, true},
			{"OwnRecordsSiblingWithAnotherWorktree", own + weftname.Suffix, other, true},
			{"SameSlugPairInAnotherHub", sameSlugInOtherHub + weftname.Suffix, sameSlugInOtherHub, true},
			{"PathsOutsideAnyHub", t.TempDir(), t.TempDir(), true},
		}
		for _, tt := range tests {
			args := []string{"push"}
			if tt.weftPath != "" {
				args = append(args, "--weft-path", tt.weftPath)
			}
			if tt.warpPath != "" {
				args = append(args, "--warp-path", tt.warpPath)
			}
			code, out := runUnderParent(t, args...)
			if refused := strings.Contains(out, refusalMarker); refused != tt.refused {
				t.Errorf("%s: %v under %s refused = %v; want %v; output: %s", tt.name, args, webster, refused, tt.refused, out)
			}
			if tt.refused && code != 1 {
				t.Errorf("%s: %v under %s = %d; want exit 1", tt.name, args, webster, code)
			}
		}

		for _, args := range [][]string{{"add", "slug", "--warp-path", "x"}, {"clone", "u", "--warp-path", "x"}, {"status", "--weft-path", "x"}} {
			if code, out := runUnderParent(t, args...); code != 1 || !strings.Contains(out, refusalMarker) {
				t.Errorf("%v under %s = %d, output %s; want a guard refusal", args, webster, code, out)
			}
		}
	})

	t.Run("a task role runs mutating verbs only in a hub under its own worktree's sandbox root", func(t *testing.T) {
		t.Setenv(agentname.StrandNameEnv, webster)
		hubs := t.TempDir()
		recordShortname(t, hubs, "ly")
		own := fakeWorktree(t, hubs, "slug")
		other := fakeWorktree(t, hubs, "other")
		notWorktree := filepath.Join(t.TempDir(), "slug")
		ownSandboxHub := sandboxHubDir(t, own)
		ownSandboxRoot := filepath.Dir(ownSandboxHub)
		otherHubs := t.TempDir()
		recordShortname(t, otherHubs, "zz")
		sameSlugInOtherHub := fakeWorktree(t, otherHubs, "slug")

		nestedHub := filepath.Join(own, "sub", lymdirs.DotLymDirName, lymdirs.HardenSandboxDirName, "hub-1")
		if err := os.MkdirAll(nestedHub, 0o755); err != nil {
			t.Fatal(err)
		}
		escape := filepath.Join(ownSandboxRoot, "escape")
		if err := fslink.CreateDirLink(escape, t.TempDir()); err != nil {
			t.Fatal(err)
		}
		dangling := filepath.Join(ownSandboxRoot, "dangling")
		if err := fslink.CreateDirLink(dangling, filepath.Join(t.TempDir(), "absent")); err != nil {
			t.Fatal(err)
		}

		// A worktree whose records sibling holds a `.lym` with no sandbox root yet.
		freshHubs := t.TempDir()
		recordShortname(t, freshHubs, "ly")
		fresh := fakeWorktree(t, freshHubs, "slug")
		if err := os.MkdirAll(filepath.Join(fresh+weftname.Suffix, lymdirs.DotLymDirName), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := fslink.CreateDirLink(filepath.Join(fresh, lymdirs.DotLymDirName), filepath.Join(fresh+weftname.Suffix, lymdirs.DotLymDirName)); err != nil {
			t.Fatal(err)
		}

		// A worktree anchored at its subdirectory sub keeps its `.lym` link, and so its sandbox root, at the anchor.
		anchoredHubs := t.TempDir()
		recordShortname(t, anchoredHubs, "ly")
		anchored := fakeWorktree(t, anchoredHubs, "slug")
		anchoredLym := filepath.Join(anchored+weftname.Suffix, "sub", lymdirs.DotLymDirName)
		if err := os.MkdirAll(filepath.Join(anchoredLym, lymdirs.HardenSandboxDirName, "hub-1"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(anchored+weftname.Suffix, lymcwd.AnchorFileName), []byte("sub\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(anchored, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := fslink.CreateDirLink(filepath.Join(anchored, "sub", lymdirs.DotLymDirName), anchoredLym); err != nil {
			t.Fatal(err)
		}
		anchoredSandboxHub := filepath.Join(anchored, "sub", lymdirs.DotLymDirName, lymdirs.HardenSandboxDirName, "hub-1")
		rootOfAnchoredHub := filepath.Join(anchored, lymdirs.DotLymDirName, lymdirs.HardenSandboxDirName, "hub-1")
		if err := os.MkdirAll(rootOfAnchoredHub, 0o755); err != nil {
			t.Fatal(err)
		}

		// Each form fails at its own worktree resolution once the guard lets it through, so none spawns;
		// clone's three URLs stop it at its usage check.
		mutatingForms := [][]string{
			{"add", "slug"}, {"push"}, {"pull"}, {"sync"}, {"reconcile"}, {"checkout"},
			{"remove", "slug"}, {"cleanup", "--apply"}, {"clone", "a", "b", "c"},
		}
		tests := []struct {
			name    string
			cwd     string
			refused bool
		}{
			{"OwnSandboxHub", ownSandboxHub, false},
			{"OwnSandboxHubInItsRecordsSiblingForm", filepath.Join(own+weftname.Suffix, lymdirs.DotLymDirName, lymdirs.HardenSandboxDirName, "hub-1"), false},
			{"LinkIntoOwnSandboxHub", linkTo(t, ownSandboxHub), false},
			{"OtherWorktreesSandboxHub", sandboxHubDir(t, other), true},
			{"SandboxRootOfADirectoryNoWorktree", sandboxHubDir(t, notWorktree), true},
			{"SameSlugWorktreeInAnotherHub", sandboxHubDir(t, sameSlugInOtherHub), true},
			{"OwnWorktreeOutsideItsSandboxRoot", own, true},
			{"SandboxRootBelowASubdirectoryOfOwnWorktree", nestedHub, true},
			{"LinkInsideOwnSandboxRootPointingOut", escape, true},
			{"OwnSandboxHubAtASubfolderAnchor", anchoredSandboxHub, false},
			{"SandboxRootAtTheRootOfASubfolderAnchoredWorktree", rootOfAnchoredHub, true},
		}
		for _, tt := range tests {
			for _, args := range mutatingForms {
				code, out := runUnderParentIn(t, tt.cwd, args...)
				if refused := strings.Contains(out, refusalMarker); refused != tt.refused {
					t.Errorf("%s: %v under %s refused = %v; want %v; output: %s", tt.name, args, webster, refused, tt.refused, out)
				}
				if tt.refused && code != 1 {
					t.Errorf("%s: %v under %s = %d; want exit 1", tt.name, args, webster, code)
				}
			}
		}

		cloneTests := []struct {
			name    string
			cwd     string
			into    string
			refused bool
		}{
			{"IntoOwnSandboxRootFromItsWorktree", own, filepath.Join(own, lymdirs.DotLymDirName, lymdirs.HardenSandboxDirName, "hub-2"), false},
			{"RelativeIntoOwnSandboxRootFromItsWorktree", own, filepath.Join(lymdirs.DotLymDirName, lymdirs.HardenSandboxDirName, "hub-3"), false},
			{"IntoAnotherDirectoryFromOwnSandboxHub", ownSandboxHub, hubs, true},
			{"IntoBelowALinkPointingOutOfOwnSandboxRoot", own, filepath.Join(escape, "new"), true},
			{"IntoADanglingLinkInOwnSandboxRoot", own, dangling, true},
			{"IntoOwnSandboxRootThatDoesNotExistYet", fresh, filepath.Join(fresh, lymdirs.DotLymDirName, lymdirs.HardenSandboxDirName, "hub-1"), false},
		}
		for _, tt := range cloneTests {
			_, out := runUnderParentIn(t, tt.cwd, "clone", "--into", tt.into, "a", "b", "c")
			if refused := strings.Contains(out, refusalMarker); refused != tt.refused {
				t.Errorf("%s: clone --into %s refused = %v; want %v; output: %s", tt.name, tt.into, refused, tt.refused, out)
			}
		}

		if code, out := runUnderParentIn(t, ownSandboxHub, "pull", "--weft-path", "/x"); code != 1 || !strings.Contains(out, "refuses the path flags") {
			t.Errorf("pull --weft-path from the own sandbox hub = %d, output %s; want the path-flag refusal", code, out)
		}
	})

	t.Run("a research or driver run's darn writer adds and removes only its own bench pairs, from its task worktree", func(t *testing.T) {
		const writer = "ly:slug:darn"
		research := benchTaskWorktree(t, shedrun.RecipeDarn, runprofile.ResearchProfile)
		driver := benchTaskWorktree(t, shedrun.RecipeDarn, runprofile.DriverProfile)
		if err := os.MkdirAll(research+weftname.Suffix, 0o755); err != nil {
			t.Fatal(err)
		}
		other := fakeWorktree(t, filepath.Dir(research), "other")
		noRecord := benchTaskWorktree(t, "", "")
		light := benchTaskWorktree(t, shedrun.RecipeDarn, "light")
		tapestry := benchTaskWorktree(t, shedrun.RecipeTapestry, runprofile.ResearchProfile)
		broken := benchTaskWorktree(t, shedrun.RecipeDarn, runprofile.ResearchProfile)
		brokenLocation, err := lymcwd.ResolveWorktree(broken)
		if err != nil {
			t.Fatalf("resolve the task worktree: %v", err)
		}
		if err := os.WriteFile(filepath.Join(shedrun.UsageDir(brokenLocation), "run.json"), []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}
		// A fake worktree is its own repository, so it is its own prime and holds the batten run directory.
		researchLocation, err := lymcwd.ResolveWorktree(research)
		if err != nil {
			t.Fatalf("resolve the task worktree: %v", err)
		}
		if err := os.MkdirAll(shedrun.RunDir(researchLocation, "slug-b3"), 0o755); err != nil {
			t.Fatal(err)
		}

		tests := []struct {
			name    string
			strand  string
			cwd     string
			args    []string
			refused bool
			// reason is what a writer's refusal gives in place of the bench pair way forward, empty when it gives none.
			reason string
		}{
			{"AddFromTaskWorktree", writer, research, []string{"add", "slug-b1"}, false, ""},
			{"AddFromDriverRun", writer, driver, []string{"add", "slug-b1"}, false, ""},
			{"RemoveFromTaskWorktree", writer, research, []string{"remove", "slug-b2"}, false, ""},
			{"AddFromRecordsSibling", writer, research + weftname.Suffix, []string{"add", "slug-b1"}, false, ""},
			{"NumberedWriter", "ly:slug:darn-2", research, []string{"add", "slug-b1"}, false, ""},
			{"AddWithParent", writer, research, []string{"add", "slug-b1", "--parent", "other"}, true, ""},
			{"AddAdoptingLocal", writer, research, []string{"add", "slug-b1", "--adopt-local"}, true, ""},
			{"SlugNotABenchPair", writer, research, []string{"add", "slug-notes"}, true, ""},
			{"NoSlug", writer, research, []string{"add"}, true, ""},
			{"BenchPairOfAnotherTask", writer, research, []string{"remove", "other-b1"}, true, ""},
			{"FromAnotherWorktree", writer, other, []string{"add", "slug-b1"}, true, ""},
			{"NoRunRecord", writer, noRecord, []string{"add", "slug-b1"}, true, ""},
			{"UndecodableRunRecord", writer, broken, []string{"add", "slug-b1"}, true, "does not decode"},
			{"RunOnAnotherProfile", writer, light, []string{"add", "slug-b1"}, true, ""},
			{"RunOfAnotherRecipe", writer, tapestry, []string{"remove", "slug-b1"}, true, ""},
			{"AddOfASlugABattenRunNames", writer, research, []string{"add", "slug-b3"}, true, "a batten run directory names slug-b3"},
			{"RemoveOfASlugABattenRunNames", writer, research, []string{"remove", "slug-b3"}, true, "a batten run directory names slug-b3"},
			{"NotADarnWriter", webster, research, []string{"add", "slug-b1"}, true, ""},
		}
		for _, tt := range tests {
			t.Setenv(agentname.StrandNameEnv, tt.strand)
			code, out := runUnderParentIn(t, tt.cwd, tt.args...)
			if refused := strings.Contains(out, refusalMarker); refused != tt.refused {
				t.Errorf("%s: %v under %s refused = %v; want %v; output: %s", tt.name, tt.args, tt.strand, refused, tt.refused, out)
			}
			if !tt.refused {
				continue
			}
			if code != 1 {
				t.Errorf("%s: %v under %s = %d; want exit 1", tt.name, tt.args, tt.strand, code)
			}
			wantWayForward := tt.strand == writer && tt.reason == ""
			if strings.Contains(out, "`lym fabric add slug-b1`") != wantWayForward {
				t.Errorf("%s: refusal under %s names the bench pair way forward = %v; want %v; output: %s",
					tt.name, tt.strand, !wantWayForward, wantWayForward, out)
			}
			if !strings.Contains(out, tt.reason) {
				t.Errorf("%s: refusal under %s lacks %q: %s", tt.name, tt.strand, tt.reason, out)
			}
		}

		bench := fakeWorktree(t, filepath.Dir(research), "slug-b1")
		battenNamedBench := fakeWorktree(t, filepath.Dir(research), "slug-b3")
		lightBench := fakeWorktree(t, filepath.Dir(light), "slug-b1")
		otherHubBench := fakeWorktree(t, filepath.Dir(benchTaskWorktree(t, shedrun.RecipeDarn, runprofile.ResearchProfile)), "slug-b1")
		recordShortname(t, filepath.Dir(otherHubBench), "zz")
		pushTests := []struct {
			name    string
			strand  string
			pair    string
			refused bool
		}{
			{"WritersBenchPair", writer, bench, false},
			{"BenchPairInAnotherHub", writer, otherHubBench, true},
			{"BenchSlugUnderAnotherRole", webster, bench, true},
			{"WriterOnAnotherProfile", writer, lightBench, true},
			{"BenchSlugABattenRunNames", writer, battenNamedBench, true},
		}
		for _, tt := range pushTests {
			t.Setenv(agentname.StrandNameEnv, tt.strand)
			args := []string{"push", "--weft-path", tt.pair + weftname.Suffix, "--warp-path", tt.pair}
			if _, out := runUnderParent(t, args...); strings.Contains(out, refusalMarker) != tt.refused {
				t.Errorf("%s: %v under %s refused = %v; want %v; output: %s", tt.name, args, tt.strand, !tt.refused, tt.refused, out)
			}
		}
	})

	t.Run("ExecuteIn with no parent passes the guard", func(t *testing.T) {
		t.Setenv(agentname.StrandNameEnv, webster)
		var buf bytes.Buffer
		clihelp.ExecuteIn(fabriccli.Command(), t.TempDir(), &buf, []string{"sync"})
		if strings.Contains(buf.String(), refusalMarker) {
			t.Errorf("sync through ExecuteIn was refused: %s", buf.String())
		}
	})
}
