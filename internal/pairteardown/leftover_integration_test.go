//go:build !windows

// leftover_integration_test.go drives RemoveOrphanPair, RemoveBenchPairs and a review pair's removals over hub pairs.
// The orphan steps each take a copy of the primed pair hub and give its pair more local work.
// The other tests are one flow over a hub that holds a pair for each of its steps, so the steps run one after another.
// Its steps pin the archive-then-remove order and the checks that run first.

package pairteardown_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// requirePairStanding fails the test unless the code worktree and the records sibling of slug are both on disk.
func requirePairStanding(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()

	for _, path := range []string{h.PairCodeWorktree(slug), h.PairRecordsSibling(slug)} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("stat %s error = %v; want the pair standing", path, err)
		}
	}
}

// requirePairGone fails the test unless neither the code worktree nor the records sibling of slug is on disk.
func requirePairGone(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()

	for _, path := range []string{h.PairCodeWorktree(slug), h.PairRecordsSibling(slug)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("stat %s error = %v; want the pair gone", path, err)
		}
	}
}

// ownerArchiveTags returns the owner archive tags of slug in the repository at dir, which may be bare.
func ownerArchiveTags(t *testing.T, dir, slug string) []string {
	t.Helper()

	return strings.Fields(gitkit.Git(t, dir, "tag", "--list", fabriclayout.OwnerArchiveTagPrefix+slug+"/*"))
}

// requireLocalWorkArchived fails the test unless the repository at dir holds one owner archive tag of slug.
// The tagged commit must hold the files addLocalWork gave the pair.
func requireLocalWorkArchived(t *testing.T, dir, slug string) {
	t.Helper()

	tags := ownerArchiveTags(t, dir, slug)
	if len(tags) != 1 {
		t.Fatalf("owner archive tags in %s = %q; want exactly one", dir, tags)
	}
	for file, want := range map[string]string{"uncommitted.txt": "uncommitted", "local.txt": "local"} {
		if got := gitkit.Git(t, dir, "show", tags[0]+":"+file); got != want {
			t.Errorf("%s at the archive tag = %q; want %q", file, got, want)
		}
	}
}

// addLocalWork gives the pair slug of h a local commit origin lacks and an uncommitted file.
func addLocalWork(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()

	code := h.PairCodeWorktree(slug)
	gitkit.CommitFile(t, code, "local.txt", "local\n", "a commit origin lacks")
	if err := os.WriteFile(filepath.Join(code, "uncommitted.txt"), []byte("uncommitted\n"), 0o644); err != nil {
		t.Fatalf("write the uncommitted file: %v", err)
	}
}

// addSubmoduleWork commits a submodule to the pair slug of h, with a commit that only the submodule holds.
// It returns the submodule's checkout.
func addSubmoduleWork(t *testing.T, h *hubforge.Hub, slug string) string {
	t.Helper()

	code := h.PairCodeWorktree(slug)
	gitkit.Git(t, code, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", h.CodeBare, "sub")
	gitkit.Git(t, code, "commit", "--quiet", "-m", "add a submodule")
	submodule := filepath.Join(code, "sub")
	// The slug keeps the commit apart from one that another pair pushed to the same origin within the same second.
	gitkit.CommitFile(t, submodule, "work.txt", "work of "+slug+"\n", "work only the submodule holds")
	gitkit.Git(t, code, "commit", "--quiet", "-m", "take the submodule's commit", "--", "sub")
	return submodule
}

// orphanHub copies the primed hub and gives its template pair a local commit origin lacks and an uncommitted file.
func orphanHub(t *testing.T) *hubforge.Hub {
	t.Helper()

	h := hubforge.CopyRegistered(t, primedPair)
	addLocalWork(t, h, hubforge.TemplatePairSlug)
	return h
}

// registerLiveProcess starts a sleeping process and registers it under slug in the hub's process registry.
// The process inherits the open files in inherited.
// The process group is killed when the test ends.
func registerLiveProcess(t *testing.T, h *hubforge.Hub, slug string, inherited ...*os.File) {
	t.Helper()

	sleeper := execkit.Command("sleep", "300")
	sleeper.ExtraFiles = inherited
	sleeper.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := sleeper.Start(); err != nil {
		t.Fatalf("start the sleeping process: %v", err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-sleeper.Process.Pid, syscall.SIGKILL)
		_ = sleeper.Wait()
	})
	record := runproc.ChildRecord(sleeper.Process.Pid, runproc.RoleBatten, []string{"sleep", "300"})
	if err := runproc.Register(fabriclayout.RunProcDir(h.Path), slug, record); err != nil {
		t.Fatalf("register the sleeping process: %v", err)
	}
}

// holdRunLockFromLiveProcess takes the run lock of the pair slug.
// It leaves the lock held by a registered sleeping process alone.
func holdRunLockFromLiveProcess(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()

	pair, err := lymcwd.NamedWorktree(h.Path, slug)
	if err != nil {
		t.Fatalf("locate the pair %s: %v", slug, err)
	}
	lockPath := shedrun.RunLock(pair, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("create the run lock's directory: %v", err)
	}
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatalf("open the run lock: %v", err)
	}
	// The flock belongs to the open file, so it stays with the child that inherits it once this handle is closed.
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("take the run lock: %v", err)
	}
	registerLiveProcess(t, h, slug, file)
}

// refuseCodePushesNaming installs a pre-receive hook on the code origin that refuses every ref whose name holds part.
// An empty part refuses every push.
func refuseCodePushesNaming(t *testing.T, h *hubforge.Hub, part string) {
	t.Helper()

	hook := filepath.Join(h.CodeBare, "hooks", "pre-receive")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatalf("create the hooks directory: %v", err)
	}
	script := "#!/bin/sh\nwhile read old new ref; do\n  case \"$ref\" in *" + part + "*) exit 1 ;; esac\ndone\n"
	if err := os.WriteFile(hook, []byte(script), 0o755); err != nil {
		t.Fatalf("write the pre-receive hook: %v", err)
	}
}

func TestRemoveOrphanPair(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// The orphan pair holds commits origin lacks on both sides and an uncommitted file.
	const slug = hubforge.TemplatePairSlug
	// requireRefused fails the test unless the removal of slug errs with wantErr and leaves the pair standing, untagged.
	requireRefused := func(t *testing.T, h *hubforge.Hub, wantErr string) {
		t.Helper()
		_, err := pairteardown.RemoveOrphanPair(context.Background(), h.Location, slug)
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("RemoveOrphanPair() error = %v; want one containing %q", err, wantErr)
		}
		requirePairStanding(t, h, slug)
		if tags := ownerArchiveTags(t, h.CodeBare, slug); len(tags) != 0 {
			t.Errorf("owner archive tags on the code origin = %q; want none", tags)
		}
	}

	t.Run("AnOrphanPairIsArchivedAndRemoved", func(t *testing.T) {
		t.Parallel()
		h := orphanHub(t)
		submodule := addSubmoduleWork(t, h, slug)
		requireRefused(t, h, "submodule sub holds 1 commit(s)")
		gitkit.Git(t, submodule, "push", "--quiet", "origin", "HEAD:refs/heads/submodule-work")

		if _, err := pairteardown.RemoveOrphanPair(context.Background(), h.Location, slug); err != nil {
			t.Fatalf("RemoveOrphanPair() error = %v; want nil", err)
		}

		requirePairGone(t, h, slug)
		requireLocalWorkArchived(t, h.CodeBare, slug)

		// With no origin to push to, the local repository keeps the tag.
		originless := orphanHub(t)
		gitkit.Git(t, originless.PrimeWorktree(), "remote", "remove", "origin")
		if _, err := pairteardown.RemoveOrphanPair(context.Background(), originless.Location, slug); err != nil {
			t.Fatalf("RemoveOrphanPair() with no origin: error = %v; want nil", err)
		}
		requirePairGone(t, originless, slug)
		requireLocalWorkArchived(t, originless.PrimeWorktree(), slug)
	})

	t.Run("ABoardEntryNamingThePairRefusesTheRemoval", func(t *testing.T) {
		t.Parallel()
		h := orphanHub(t)
		holdBoardEntry(t, h, slug)

		requireRefused(t, h, "a board entry names it")
	})

	t.Run("ABattenRunDirectoryNamingThePairRefusesTheRemoval", func(t *testing.T) {
		t.Parallel()
		h := orphanHub(t)
		if err := os.MkdirAll(shedrun.RunDir(h.Location, slug), 0o755); err != nil {
			t.Fatalf("create the batten run directory: %v", err)
		}

		requireRefused(t, h, "a batten run directory names it")
	})

	t.Run("ALiveRegisteredProcessRefusesTheRemoval", func(t *testing.T) {
		t.Parallel()
		h := orphanHub(t)
		registerLiveProcess(t, h, slug)

		requireRefused(t, h, "a process registered under it lives")
	})

	t.Run("ARefusedArchiveTagPushLeavesThePairStanding", func(t *testing.T) {
		t.Parallel()
		h := orphanHub(t)
		refuseCodePushesNaming(t, h, "")

		requireRefused(t, h, "archive the tips")
	})

	t.Run("TheScratchpadsOfItsEndedSessionsGoWithIt", func(t *testing.T) {
		t.Parallel()
		h := orphanHub(t)
		code := h.PairCodeWorktree(slug)
		sessions := scratchSessions{configDir: t.TempDir(), tempRoot: filepath.Join(t.TempDir(), fmt.Sprintf("claude-%d", os.Getuid()))}
		configDir := []yamlengine.KV{{Key: "vars.CLAUDE_CONFIG_DIR", Value: sessions.configDir}}
		if err := configengine.Set(fabricengine.ConfigDirs(h.Location), envconfig.ConfigSpec(), configengine.LayerMachine, configDir); err != nil {
			t.Fatalf("set the Claude config directory: %v", err)
		}
		ended := sessions.add(t, code, code, "111111111111")
		inUse := sessions.add(t, code, code, "222222222222")
		// A session forked from one of another worktree holds that session's record too.
		foreign := sessions.add(t, code, h.PrimeWorktree(), "333333333333")
		unnamed := filepath.Join(sessions.tempRoot, "s", "444444444444", "scratchpad")
		if err := os.MkdirAll(unnamed, 0o755); err != nil {
			t.Fatal(err)
		}
		user := execkit.Command("sleep", "300")
		user.Dir = inUse
		if err := user.Start(); err != nil {
			t.Fatalf("start the process that uses a scratchpad: %v", err)
		}
		t.Cleanup(func() {
			_ = user.Process.Kill()
			_ = user.Wait()
		})

		if _, err := pairteardown.RemoveOrphanPair(context.Background(), h.Location, slug); err != nil {
			t.Fatalf("RemoveOrphanPair() error = %v; want nil", err)
		}

		requirePairGone(t, h, slug)
		if _, err := os.Stat(ended); !os.IsNotExist(err) {
			t.Errorf("stat %s error = %v; want the ended session's scratchpad gone", ended, err)
		}
		for _, kept := range []string{inUse, foreign, unnamed} {
			if _, err := os.Stat(kept); err != nil {
				t.Errorf("stat %s error = %v; want a scratchpad in use, or of no session of the pair, kept", kept, err)
			}
		}
	})
}

// scratchSessions records Claude sessions with a scratchpad each.
type scratchSessions struct {
	// configDir is the Claude config directory that gets the transcripts.
	configDir string
	// tempRoot is Claude's own directory for temporary files, which holds the scratchpads.
	tempRoot string
}

// add records a session of worktree whose transcript names workingDirectory as where it ran.
// It returns the session's new scratchpad, named by number, which holds a file in a read-only directory.
func (s scratchSessions) add(t *testing.T, worktree, workingDirectory, number string) string {
	t.Helper()

	scratchpad := filepath.Join(s.tempRoot, "s", number, "scratchpad")
	cache := filepath.Join(scratchpad, "cache")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "build.bin"), []byte("left\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	permkit.Chmod(t, cache, 0o555)

	recorded, err := os.ReadFile(filepath.Join("..", "shuttleengine", "claudeengine", "testdata", "environment.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	line := strings.NewReplacer("/hub/task", workingDirectory, "/tmp/claude-1000/s/624318615689/scratchpad", scratchpad).Replace(string(recorded))
	project := filepath.Join(s.configDir, "projects", regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(worktree, "-"))
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "session-"+number+".jsonl"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	return scratchpad
}

func TestRemovalsOfAReviewPair(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, plainPairShape)
	run := func(request pairteardown.Request) error {
		teardown, err := pairteardown.New(h.Location)
		if err != nil {
			return err
		}
		_, err = teardown.Run(context.Background(), request)
		return err
	}
	// The requests ask for origin steps, and no removal of a review pair takes one.
	// A removal no operator asked for keeps the pair while a submodule of it holds a commit found nowhere else.
	tests := []struct {
		name               string
		slug               string
		keepsSubmoduleWork bool
		remove             func(slug string) error
	}{
		{"ALandedRunsTeardown", "landed", true, func(slug string) error {
			return run(pairteardown.Request{Slug: slug, Remote: true, Landed: true, Verdict: fabriclayout.EntryEnded})
		}},
		{"ACancelsTeardown", "cancelled", false, func(slug string) error {
			return run(pairteardown.Request{Slug: slug, Remote: true, Force: true, DiscardSubmoduleWork: true, Snapshot: true, LeaveClaim: true, Verdict: fabriclayout.EntryEnded})
		}},
		{"AnOrphansRemoval", "orphaned", true, func(slug string) error {
			_, err := pairteardown.RemoveOrphanPair(context.Background(), h.Location, slug)
			return err
		}},
		{"AnEndedRunsForcedTeardown", "ended", true, func(slug string) error {
			teardown, err := pairteardown.New(h.Location)
			if err != nil {
				return err
			}
			_, err = teardown.OriginSeams(pairteardown.SeamOptions{}).Teardown(fabriclayout.EndedTeardown{Slug: slug, EarlierSnapshot: true})
			return err
		}},
	}
	for _, tt := range tests {
		// Not parallel: each step compares the origins' refs from before its removal.
		t.Run(tt.name, func(t *testing.T) {
			// Each slug is the last segment of its branch's name,
			// and the records origin holds the author's branch of that name.
			gitkit.Git(t, h.CodeBare, "update-ref", "refs/heads/"+tt.slug, "HEAD")
			gitkit.Git(t, h.PrimeRecords(), "push", "--quiet", "origin", fabriclayout.RecordsBranchName("main")+":refs/heads/"+fabriclayout.RecordsBranchName(tt.slug))
			hubforge.AddPairWith(t, h, tt.slug, fabricengine.AddOptions{OriginBranch: tt.slug})
			code := h.PairCodeWorktree(tt.slug)
			gitkit.CommitFile(t, code, "local.txt", "local\n", "a commit origin lacks")
			if err := os.WriteFile(filepath.Join(code, "uncommitted.txt"), []byte("uncommitted\n"), 0o644); err != nil {
				t.Fatalf("write the uncommitted file: %v", err)
			}
			submodule := addSubmoduleWork(t, h, tt.slug)
			if tt.keepsSubmoduleWork {
				if err := tt.remove(tt.slug); err == nil || !strings.Contains(err.Error(), "submodule sub holds 1 commit(s)") {
					t.Fatalf("removal error = %v; want one naming the submodule's commit", err)
				}
				requirePairStanding(t, h, tt.slug)
				gitkit.Git(t, submodule, "push", "--quiet", "origin", "HEAD:refs/heads/submodule-work-"+tt.slug)
			}
			codeBefore := gitkit.Git(t, h.CodeBare, "for-each-ref")
			recordsBefore := gitkit.Git(t, h.RecordsBare, "for-each-ref")

			if err := tt.remove(tt.slug); err != nil {
				t.Fatalf("removal error = %v; want nil", err)
			}

			requirePairGone(t, h, tt.slug)
			if got := gitkit.Git(t, h.CodeBare, "for-each-ref"); got != codeBefore {
				t.Errorf("the code origin's refs after the removal = %q; want them as before, %q", got, codeBefore)
			}
			if got := gitkit.Git(t, h.RecordsBare, "for-each-ref"); got != recordsBefore {
				t.Errorf("the records origin's refs after the removal = %q; want them as before, %q", got, recordsBefore)
			}
		})
	}
}

// heldNetworkContext returns a context whose network gate reads a live pause of slug, and whether a call waited there.
// The first wait lifts the pause, so the held call goes on.
func heldNetworkContext(t *testing.T, slug string) (context.Context, *bool) {
	t.Helper()
	recordPath := filepath.Join(t.TempDir(), pauserecord.RecordFileName)
	pausedAt := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	setLive := func(live ...pauserecord.Entry) {
		if _, err := pauserecord.Update(recordPath, pausedAt, func(record *pauserecord.Record) error {
			record.Live = live
			return nil
		}); err != nil {
			t.Errorf("pauserecord.Update() = %v; want nil", err)
		}
	}
	setLive(pauserecord.Entry{Scope: slug, PausedAt: pausedAt})
	held := false
	gate := pauserecord.Gate{
		Geometry: pauserecord.Geometry{RecordPath: recordPath, Slug: slug},
		PID:      os.Getpid(),
		Notify:   func(string) {},
		Sleep: func(context.Context, time.Duration) error {
			held = true
			setLive()
			return nil
		},
	}
	return pauserecord.WithGate(context.Background(), gate), &held
}

func TestRemoveBenchPairs(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// The pair sharedPrefix only shares the task's prefix, so every call leaves it standing.
	// A submodule of the pair submoduleWork holds a commit found nowhere else, so every call leaves that pair too.
	const (
		task          = "ta"
		ended         = "ta-b1"
		kept          = "ta-b2"
		submoduleWork = "ta-b5"
		sharedPrefix  = "ta-notes"
	)
	h := hubforge.CopyHub(t, plainPairShape)
	// requireRemoved fails the test unless removed holds exactly the slugs of want, in any order.
	requireRemoved := func(t *testing.T, removed, want []string) {
		t.Helper()
		slices.Sort(removed)
		if !slices.Equal(removed, want) {
			t.Errorf("RemoveBenchPairs() = %q; want %q", removed, want)
		}
	}

	// Not parallel: the steps share one hub and task.
	t.Run("LiveAndBoardNamedPairsAreEndedOrKeptAndTheRestArchivedAndRemoved", func(t *testing.T) {
		for _, slug := range []string{ended, kept, submoduleWork, sharedPrefix} {
			hubforge.AddPair(t, h, slug)
		}
		addSubmoduleWork(t, h, submoduleWork)
		code := h.PairCodeWorktree(ended)
		gitkit.CommitFile(t, code, "local.txt", "local\n", "a commit origin lacks")
		if err := os.WriteFile(filepath.Join(code, "uncommitted.txt"), []byte("uncommitted\n"), 0o644); err != nil {
			t.Fatalf("write the uncommitted file: %v", err)
		}
		holdRunLockFromLiveProcess(t, h, ended)
		holdBoardEntry(t, h, kept)
		network, held := heldNetworkContext(t, task)

		removed, err := pairteardown.RemoveBenchPairs(context.Background(), network, h.Location, task)

		if err != nil {
			t.Fatalf("RemoveBenchPairs() error = %v; want nil", err)
		}
		if !*held {
			t.Error("RemoveBenchPairs() waited at no gate; want the archive's pushes held by the pause its network context's gate reads")
		}
		requireRemoved(t, removed, []string{ended})
		requirePairGone(t, h, ended)
		requirePairStanding(t, h, kept)
		requirePairStanding(t, h, submoduleWork)
		requirePairStanding(t, h, sharedPrefix)
		tags := ownerArchiveTags(t, h.CodeBare, ended)
		if len(tags) != 1 {
			t.Fatalf("owner archive tags of %s on the code origin = %q; want exactly one", ended, tags)
		}
		if got := gitkit.Git(t, h.CodeBare, "show", tags[0]+":uncommitted.txt"); got != "uncommitted" {
			t.Errorf("uncommitted.txt at the archive tag = %q; want %q", got, "uncommitted")
		}
	})

	// Not parallel, and last: its hook that refuses an archive tag push stays on the code origin.
	t.Run("ARefusedArchiveTagPushKeepsTheBenchPair", func(t *testing.T) {
		// The archived pair holds nothing origin lacks, so its removal pins that a pair with nothing to archive goes too.
		const (
			archived = "ta-b3"
			refused  = "ta-b4"
		)
		for _, slug := range []string{archived, refused} {
			hubforge.AddPair(t, h, slug)
		}
		gitkit.CommitFile(t, h.PairCodeWorktree(refused), "second.txt", "second\n", "a commit origin lacks")
		refuseCodePushesNaming(t, h, refused)

		removed, err := pairteardown.RemoveBenchPairs(context.Background(), context.Background(), h.Location, task)

		if err == nil || !strings.Contains(err.Error(), "archive the tips of the bench pair") {
			t.Errorf("RemoveBenchPairs() error = %v; want one containing %q", err, "archive the tips of the bench pair")
		}
		requireRemoved(t, removed, []string{archived})
		requirePairGone(t, h, archived)
		requirePairStanding(t, h, refused)
		requirePairStanding(t, h, kept)
		requirePairStanding(t, h, sharedPrefix)
	})
}
