// session_test.go covers which sessions narrow, the ruleset of a narrowed session and the pane line that narrows it.

package areaengine_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSessionDomain covers NarrowsToPair, SessionRuleset and SessionLaunchLine.
func TestSessionDomain(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	narrows := []struct {
		name   string
		strand string
		want   bool
	}{
		{"TaskWriterNarrows", "lym:feat:darn", true},
		{"TaskNumberedWriterNarrows", "lym:feat:darn-2", true},
		{"TaskRoleNamedLikeDriverNarrows", "lym:feat:drivers", true},
		{"PrimeSessionKeepsHub", "lym:intake", false},
		{"PrimeOrchKeepsHub", "lym:orch", false},
		{"BeamOrchKeepsHub", "lym:beam:orch", false},
		{"TaskDriverKeepsHub", "lym:feat:driver", false},
		{"TaskNumberedDriverKeepsHub", "lym:feat:driver-2", false},
		{"TaskTacklerKeepsHub", "lym:feat:tackler", false},
		{"TaskPiecerKeepsHub", "lym:feat:piecer", false},
		{"TaskWebsterKeepsHub", "lym:feat:webster", false},
		{"TaskWeaverKeepsHub", "lym:feat:weaver", false},
	}
	hubWideRoles := []string{"orch", "driver", "tackler", "piecer", "webster", "weaver"}
	for _, tt := range narrows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := areaengine.NarrowsToPair(tt.strand, hubWideRoles)
			if err != nil || got != tt.want {
				t.Errorf("NarrowsToPair(%q) = %v, %v; want %v, nil", tt.strand, got, err, tt.want)
			}
		})
	}

	for _, strand := range []string{"", "lym"} {
		t.Run("UnparsableName_"+strand, func(t *testing.T) {
			t.Parallel()
			if _, err := areaengine.NarrowsToPair(strand, hubWideRoles); err == nil || !strings.Contains(err.Error(), "way forward") {
				t.Errorf("NarrowsToPair(%q) error = %v; want a refusal naming the way forward", strand, err)
			}
		})
	}

	// The rights, as the kernel header numbers them.
	const (
		read     = 1<<2 | 1<<3
		readExec = read | 1<<0
		writable = 1<<16 - 1
		connect  = 1 << 16
	)
	rule := func(path string, access uint64) areaengine.Rule {
		return areaengine.Rule{Path: path, Access: access, Source: "derived", Dir: true}
	}
	hubRules := []areaengine.Rule{
		rule("/proc", read),
		rule("/home/u/Code/hub", writable),
		rule("/tmp/lyma-1000-ab", writable),
		rule("/tmp/lym-1000/creel", connect),
	}
	places := func() areaengine.SessionPlaces {
		return areaengine.SessionPlaces{
			HubRoot:  "/home/u/Code/hub",
			Worktree: "/home/u/Code/hub/feat",
			Records:  "/home/u/Code/hub/feat-records",
			Bolt:     "/home/u/Code/hub/board",
			AreaRoot: "/tmp/lyma-1000-ab",
			TempDir:  "/tmp/lyma-1000-ab/run",
			GitCommonDirs: []string{
				"/home/u/Code/hub/main/.git", "/home/u/Code/hub/main-records/.git", "/home/u/Code/hub/main-records/.git",
			},
			FarmDir: "/home/u/Code/hub/board/.lym/farm",
			LymDir:  "/home/u/Code/hub/main/bin",
		}
	}

	t.Run("RulesetGrantsThePairInPlaceOfTheHub", func(t *testing.T) {
		t.Parallel()
		want := []areaengine.Rule{
			rule("/proc", read),
			rule("/tmp/lym-1000/creel", connect),
			rule("/home/u/Code/hub/feat", writable),
			rule("/home/u/Code/hub/feat-records", writable),
			rule("/home/u/Code/hub/board", writable),
			rule("/home/u/Code/hub/main/.git", writable),
			rule("/home/u/Code/hub/main-records/.git", writable),
			rule("/tmp/lyma-1000-ab/run", writable),
			rule("/home/u/Code/hub/board/.lym/farm", connect),
			rule("/home/u/Code/hub/main/bin", readExec),
		}
		got, err := areaengine.SessionRuleset(hubRules, places())
		if err != nil {
			t.Fatalf("SessionRuleset() error = %v; want nil", err)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("SessionRuleset() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("LymOutsideHubAndNoFarmDirectoryGetNoRule", func(t *testing.T) {
		t.Parallel()
		outside := places()
		outside.LymDir = "/opt/lym/bin"
		outside.FarmDir = ""
		got, err := areaengine.SessionRuleset(hubRules, outside)
		if err != nil {
			t.Fatalf("SessionRuleset() error = %v; want nil", err)
		}
		for _, rule := range got {
			if rule.Path == "/opt/lym/bin" || rule.Path == "" {
				t.Errorf("SessionRuleset() holds the rule %+v; want none for the lym outside the hub or an empty path", rule)
			}
		}
	})

	t.Run("RulesetWithNoHubRootRuleIsRefused", func(t *testing.T) {
		t.Parallel()
		_, err := areaengine.SessionRuleset([]areaengine.Rule{rule("/proc", read)}, places())
		if err == nil || !strings.Contains(err.Error(), "/home/u/Code/hub") || !strings.Contains(err.Error(), "lym area stop") {
			t.Errorf("SessionRuleset() error = %v; want a refusal naming the hub root and `lym area stop`", err)
		}
	})

	t.Run("RulesetWithNoAreaRootRuleIsRefused", func(t *testing.T) {
		t.Parallel()
		noAreaRoot := []areaengine.Rule{rule("/proc", read), rule("/home/u/Code/hub", writable)}
		_, err := areaengine.SessionRuleset(noAreaRoot, places())
		if err == nil || !strings.Contains(err.Error(), "/tmp/lyma-1000-ab") || !strings.Contains(err.Error(), "lym area stop") {
			t.Errorf("SessionRuleset() error = %v; want a refusal naming the area root and `lym area stop`", err)
		}
	})

	sh := shell.Posix()
	lines := []struct {
		name string
		line string
		want string
	}{
		{"ProviderLineRunsThroughTheVerb", `claude --name 'it'`, `'/opt/lym/bin/lym' area session --command 'claude --name '\''it'\'''`},
		{"EmptyLineStays", "", ""},
		{"ExitLineStays", sh.Exit(), sh.Exit()},
	}
	for _, tt := range lines {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := areaengine.SessionLaunchLine(sh, "/opt/lym/bin/lym", tt.line); got != tt.want {
				t.Errorf("SessionLaunchLine(%q) = %q; want %q", tt.line, got, tt.want)
			}
		})
	}
}
