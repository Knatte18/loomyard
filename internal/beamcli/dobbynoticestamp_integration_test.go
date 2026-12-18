// dobbynoticestamp_integration_test.go proves how a dobby's lines about a run reach the orch:
// each goes out as one of the dobby's autonomy module's mails, whatever the run's autonomy level.
// It also proves that a run's refused autonomy reaches the orch when the dobby lists the run.
// The proof runs over a real hub, with creel's daemon in process on a fake delivery.

package beamcli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// refusalPrefix opens the dobby's mail telling its orch of run task1's refused value.
// The rest names the setting file's path, so the mail is matched by its opening alone.
const refusalPrefix = "the beam.autonomy of run task1 is refused, so its notices carry autonomy: halts"

// autonomyMailPrefix opens an autonomy module's mail about a line.
// The line's kind and slug follow, then a colon and the path of the forward file that holds the line.
const autonomyMailPrefix = "[autonomy] "

// postedMail is a mail the creel log shows posted, by its sender and subject.
type postedMail struct{ from, subject string }

// journaledPost is a posted record of creel's journal, which carries the tags the log leaves out.
type journaledPost struct{ Event, Body, Topic, Run string }

// startPrimeOrch makes the prime's orch of hub h a live strand on an in-process creel daemon.
// It returns the hub's shortname.
func startPrimeOrch(t *testing.T, h *hubforge.Hub) string {
	t.Helper()
	prime := h.Location
	slack, err := hubgeom.SlackGeometry(prime.HubPath)
	if err != nil {
		t.Fatalf("SlackGeometry = %v; want nil", err)
	}
	receiver := slack.Shortname + ":orch-held"
	if err := orchengine.SaveState(orchcli.PrimePaths(prime), orchengine.State{Phase: orchengine.PhaseIdle, Strand: "g1"}); err != nil {
		t.Fatalf("orchengine.SaveState() = %v; want nil", err)
	}
	reedState := &reedengine.ReedState{Strands: []reedengine.Strand{{GUID: "g1", Name: receiver}}}
	if err := reedengine.SaveState(filepath.Join(prime.AnchorPath(), lymdirs.DotLymDirName), reedState); err != nil {
		t.Fatalf("reedengine.SaveState() = %v; want nil", err)
	}
	startCreelDaemon(t, h, receiver)
	return slack.Shortname
}

// orchMailHub returns a hub with the pair task1, whose prime's orch is a live strand on an in-process creel daemon.
// The hub's stencils are seeded, so an autonomy module can write its forward files.
// It also returns the hub's shortname and task1's code worktree.
func orchMailHub(t *testing.T) (*hubforge.Hub, string, *lymcwd.Location) {
	t.Helper()
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, "task1")
	stencilkit.SeedInto(t, fabriclayout.StencilsDir(h.Location.HubPath))
	shortname := startPrimeOrch(t, h)
	task, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("task1"))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(task1) = %v; want nil", err)
	}
	return h, shortname, task
}

// writeAutonomy sets value as the beam.autonomy of the run whose code worktree is task.
func writeAutonomy(t *testing.T, task *lymcwd.Location, value string) {
	t.Helper()
	path := configengine.ConfigFile(task.AnchorPath(), "beam")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("autonomy: "+value+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// postedMails returns the mails the creel log of the hub of prime shows posted, in order.
// A refusal mail's subject is cut to refusalPrefix, and an autonomy module's to its kind and slug.
// A mail that was superseded fails the test, since every mail here must stand unread.
func postedMails(t *testing.T, prime *lymcwd.Location) []postedMail {
	t.Helper()
	reader, err := creelcli.NewProgramClient(prime, "CHECK")
	if err != nil {
		t.Fatalf("NewProgramClient(CHECK) = %v; want nil", err)
	}
	entries, err := reader.Log(creelengine.LogFilter{})
	if err != nil {
		t.Fatalf("Log() = %v; want nil", err)
	}
	var got []postedMail
	for _, entry := range entries {
		if entry.Event == "posted" {
			subject := entry.Subject
			if strings.HasPrefix(subject, refusalPrefix) {
				subject = refusalPrefix
			}
			if strings.HasPrefix(subject, autonomyMailPrefix) {
				subject = subject[:strings.Index(subject, ":")+1]
			}
			got = append(got, postedMail{entry.From, subject})
		}
		if entry.Event == "undelivered" && entry.Reason == creelengine.SupersededReason {
			t.Errorf("message %d was superseded; want every mail standing unread", entry.ID)
		}
	}
	return got
}

// journaledPosts returns the posted records of the creel journal of the hub of prime, in order.
// The log shows no tags, so a test that checks them reads the journal.
func journaledPosts(t *testing.T, prime *lymcwd.Location) []journaledPost {
	t.Helper()
	creel, err := hubgeom.CreelGeometry(prime.HubPath, t.TempDir())
	if err != nil {
		t.Fatalf("CreelGeometry() = %v; want nil", err)
	}
	days, err := filepath.Glob(filepath.Join(creel.JournalDir, "*"))
	if err != nil {
		t.Fatalf("Glob(%q) = %v; want nil", creel.JournalDir, err)
	}
	var posts []journaledPost
	for _, day := range days {
		data, err := os.ReadFile(day)
		if err != nil {
			t.Fatalf("ReadFile(%q) = %v; want nil", day, err)
		}
		for line := range strings.Lines(string(data)) {
			var record journaledPost
			if err := json.Unmarshal([]byte(line), &record); err != nil {
				t.Fatalf("Unmarshal(%q) = %v; want nil", line, err)
			}
			if record.Event == "posted" {
				posts = append(posts, record)
			}
		}
	}
	return posts
}

// TestHubDobbyDeps_RunLinesGoOutThroughTheModule proves a dobby's run lines reach the orch as its module's mails.
// The subtests share one hub and its creel log, and run in order:
// the second reads the mails posted after the first has finished.
func TestHubDobbyDeps_RunLinesGoOutThroughTheModule(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h, shortname, task := orchMailHub(t)
	prime := h.Location

	// ModuleMailsEachLine pins the dobby's hand-off of its lines about a run:
	// the gate-hold notice, the run notice and the watch line.
	// The prime's dobby signs unscoped and a beam's dobby signs in its own scope, and both name the run "task1".
	// The dobby's autonomy module mails the orch one mail per line, signed in the same scope, at the lowest level too.
	// The run's level is read from its beam.yaml when each line is handed on.
	// The dobby tells its orch of a refused value once, before the first line the module takes.
	// A read that succeeds ends that episode, so a later refusal is told again.
	// A watch line carries its run's tag and no topic, so no mail here replaces another unread one.
	t.Run("ModuleMailsEachLine", func(t *testing.T) {
		tests := []struct {
			name string
			// dobby names the dobby's worktree, and autonomy is the run's beam.yaml value.
			dobby, autonomy string
			// scope is what precedes the program name in the dobby's and the module's senders.
			scope string
			// wantRefusal says the dobby tells its orch of the refused value once, before the first line the module takes.
			wantRefusal bool
		}{
			{"PrimeDobbyHalts", prime.WorktreeName, "halts", shortname + ":", false},
			{"BeamDobbyRefused", "task1", "maybe", shortname + ":task1:", true},
		}
		var want []postedMail
		var wantNoticeLines []string
		wantWatchPosts := 0
		for _, tt := range tests {
			dobbySender, moduleSender := tt.scope+"DOBBY", tt.scope+"AUTONOMY"
			// mailOf is the module's mail of a line of kind.
			mailOf := func(kind string) postedMail {
				return postedMail{moduleSender, autonomyMailPrefix + kind + " task1:"}
			}

			geom, err := hubgeom.DobbyGeometry(prime, tt.dobby)
			if err != nil {
				t.Fatalf("%s: DobbyGeometry = %v; want nil", tt.name, err)
			}
			deps, err := hubDobbyDeps(prime, geom)
			if err != nil {
				t.Fatalf("%s: hubDobbyDeps = %v; want nil", tt.name, err)
			}
			writeAutonomy(t, task, tt.autonomy)
			if tt.wantRefusal {
				want = append(want, postedMail{dobbySender, refusalPrefix})
			}
			holdLine := tt.name + ": a gate slot is held"
			if err := deps.GateHolds.Post(t.Context(), "task1", holdLine); err != nil {
				t.Fatalf("%s: GateHolds.Post = %v; want nil", tt.name, err)
			}
			want = append(want, mailOf("gate-hold"))

			line := tt.name + ": the driver died"
			if err := deps.RunNotices.Post(t.Context(), "task1", line); err != nil {
				t.Fatalf("%s: RunNotices.Post = %v; want nil", tt.name, err)
			}
			want = append(want, mailOf("run-notice"))
			wantNoticeLines = append(wantNoticeLines, line)

			watchLine := tt.name + ": the run halted"
			if posted, err := deps.RunWatch.Post(t.Context(), "task1", watchLine); !posted || err != nil {
				t.Fatalf("%s: RunWatch.Post = %v, %v; want true, nil", tt.name, posted, err)
			}
			want = append(want, mailOf("run-watch"))
			wantWatchPosts++

			if !tt.wantRefusal {
				continue
			}
			// These reads go through the same deps, which hold the open episode.
			// They post watch lines, since a second run notice would replace the unread one above.
			for _, later := range []struct {
				autonomy, line string
				wantRefusal    bool
			}{
				{"halts", tt.name + ": the value is fixed", false},
				{tt.autonomy, tt.name + ": the value is refused again", true},
			} {
				writeAutonomy(t, task, later.autonomy)
				if posted, err := deps.RunWatch.Post(t.Context(), "task1", later.line); !posted || err != nil {
					t.Fatalf("%s: RunWatch.Post = %v, %v; want true, nil", later.line, posted, err)
				}
				wantWatchPosts++
				if later.wantRefusal {
					want = append(want, postedMail{dobbySender, refusalPrefix})
				}
				want = append(want, mailOf("run-watch"))
			}
		}

		if got := postedMails(t, prime); !slices.Equal(got, want) {
			t.Errorf("the posted mails = %q; want %q", got, want)
		}

		var noticeFiles []string
		watchPosts := 0
		for _, post := range journaledPosts(t, prime) {
			if path, isNotice := strings.CutPrefix(post.Body, autonomyMailPrefix+"run-notice task1: "); isNotice {
				noticeFiles = append(noticeFiles, path)
				if want := runNoticeTags("task1"); post.Topic != want.Topic || post.Run != want.Run {
					t.Errorf("run-notice forward %q has topic %q and run %q; want the run notice's tags, %q and %q",
						post.Body, post.Topic, post.Run, want.Topic, want.Run)
				}
			}
			if strings.HasPrefix(post.Body, autonomyMailPrefix+"gate-hold task1: ") {
				if want := gateHoldTags("task1"); post.Topic != want.Topic || post.Run != want.Run {
					t.Errorf("gate-hold forward %q has topic %q and run %q; want the gate hold's tags, %q and %q",
						post.Body, post.Topic, post.Run, want.Topic, want.Run)
				}
			}
			if !strings.HasPrefix(post.Body, autonomyMailPrefix+"run-watch task1:") {
				continue
			}
			watchPosts++
			if post.Topic != "" || post.Run != "task1" {
				t.Errorf("watch mail %q has topic %q and run %q; want no topic and run task1", post.Body, post.Topic, post.Run)
			}
		}
		if watchPosts != wantWatchPosts {
			t.Errorf("the journal holds %d posted watch mails; want %d", watchPosts, wantWatchPosts)
		}

		// The forward file gives the run notice to the orch at any level, and quotes the line.
		if len(noticeFiles) != len(wantNoticeLines) {
			t.Fatalf("the journal holds %d run-notice forward files; want %d", len(noticeFiles), len(wantNoticeLines))
		}
		for i, wantLine := range wantNoticeLines {
			data, err := os.ReadFile(noticeFiles[i])
			if err != nil {
				t.Fatalf("ReadFile(%q) = %v; want nil", noticeFiles[i], err)
			}
			content := string(data)
			firstLine, _, _ := strings.Cut(content, "\n")
			if wantFirstLine := "kind: run-notice; verdict: orch"; firstLine != wantFirstLine {
				t.Errorf("the first line of %q = %q; want %q", noticeFiles[i], firstLine, wantFirstLine)
			}
			if quoted := "```\n" + wantLine + "\n```\n"; !strings.Contains(content, quoted) {
				t.Errorf("%q holds no quote of %q, in %q", noticeFiles[i], wantLine, content)
			}
		}
	})

	// RunListingPostsARefusedAutonomy pins that listing a run reports its refused beam.autonomy.
	// The dobby tells its orch with no mail about the run to hand on.
	// A second listing and a later line handed on post no second refusal.
	t.Run("RunListingPostsARefusedAutonomy", func(t *testing.T) {
		postedBefore := len(postedMails(t, prime))
		seedBattenRun(t, prime, "task1")
		writeAutonomy(t, task, "maybe")
		geom, err := hubgeom.DobbyGeometry(prime, prime.WorktreeName)
		if err != nil {
			t.Fatalf("DobbyGeometry(prime) = %v; want nil", err)
		}
		deps, err := hubDobbyDepsStarting(prime, geom, func(runpusher.Target) (bool, error) { return false, nil })
		if err != nil {
			t.Fatalf("hubDobbyDepsStarting(prime) = %v; want nil", err)
		}

		for range 2 {
			runs, err := deps.Runs()
			if err != nil || len(runs) != 1 || runs[0].Slug != "task1" {
				t.Fatalf("Runs() = %+v, %v; want the run task1 alone, nil", runs, err)
			}
		}
		// Checked before any line handed on, which would post the refusal itself.
		want := []postedMail{{shortname + ":DOBBY", refusalPrefix}}
		if got := postedMails(t, prime)[postedBefore:]; !slices.Equal(got, want) {
			t.Errorf("the mails posted by the listings = %q; want %q", got, want)
		}

		if posted, err := deps.RunWatch.Post(t.Context(), "task1", "the run halted"); !posted || err != nil {
			t.Fatalf("RunWatch.Post = %v, %v; want true, nil", posted, err)
		}
		want = append(want, postedMail{shortname + ":AUTONOMY", autonomyMailPrefix + "run-watch task1:"})
		if got := postedMails(t, prime)[postedBefore:]; !slices.Equal(got, want) {
			t.Errorf("the mails posted after the watch line = %q; want %q", got, want)
		}
	})
}
