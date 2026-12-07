// inside_test.go covers the inside test and the scope scan over a fake proc tree.
// Every status file and cgroup file is a recording of the host kernel.
// internal/testkit/prockit/testdata/SOURCES.md lists their sources.

package areaengine_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/prockit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// withoutLine returns text with every line that opens with prefix cut out.
func withoutLine(text, prefix string) string {
	var kept []string
	for _, line := range strings.SplitAfter(text, "\n") {
		if !strings.HasPrefix(line, prefix) {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "")
}

// TestProcArea covers the hub key of the area a process is inside, and the processes inside none.
func TestProcArea(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	filtered := prockit.Recording(t, "status-with-filters.txt")
	noFilter := prockit.Recording(t, "status-no-filter.txt")
	withoutCount := withoutLine(filtered, "Seccomp_filters:")
	session := prockit.Recording(t, "cgroup-session-scope.txt")
	lymPane := prockit.Recording(t, "cgroup-lym-pane-scope.txt")
	paneScope := prockit.Recording(t, "cgroup-area-pane-scope.txt")
	deletedScope := prockit.Recording(t, "cgroup-area-deleted-scope.txt")

	tests := []struct {
		name    string
		status  string
		cgroup  string
		wantKey string
		wantIn  bool
	}{
		{"FilterAndAreaScope", filtered, paneScope, "lym-hub-0123abcd", true},
		{"NoFilterAndAreaScope", noFilter, paneScope, "", false},
		{"FilterAndSessionScope", filtered, session, "", false},
		{"FilterAndScopeOfNoArea", filtered, lymPane, "", false},
		{"DeletedAreaScope", filtered, deletedScope, "lym-hub-0123abcd", true},
		{"StatusWithoutFilterCount", withoutCount, paneScope, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			prockit.WriteEntry(t, root, "100", tt.status, tt.cgroup)
			gotKey, gotIn, err := areaengine.Proc{Root: root}.Area(100)
			if err != nil || gotKey != tt.wantKey || gotIn != tt.wantIn {
				t.Errorf("Area(100) = %q, %v, %v; want %q, %v, nil", gotKey, gotIn, err, tt.wantKey, tt.wantIn)
			}
		})
	}

	t.Run("MissingProcess", func(t *testing.T) {
		t.Parallel()
		if _, _, err := (areaengine.Proc{Root: t.TempDir()}).Area(100); err == nil {
			t.Error("Area(100) error = nil; want an error for a process with no directory")
		}
	})
}

// TestProcInsideOtherArea covers whether a process is inside the area of a hub other than a given one.
func TestProcInsideOtherArea(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const ownKey = "lym-hub-0123abcd"
	filtered := prockit.Recording(t, "status-with-filters.txt")
	noFilter := prockit.Recording(t, "status-no-filter.txt")
	session := prockit.Recording(t, "cgroup-session-scope.txt")
	paneScope := prockit.Recording(t, "cgroup-area-pane-scope.txt")
	deletedScope := prockit.Recording(t, "cgroup-area-deleted-scope.txt")
	otherScope := prockit.Recording(t, "cgroup-other-area-scope.txt")
	otherDeletedScope := prockit.Recording(t, "cgroup-other-area-deleted-scope.txt")

	tests := []struct {
		name   string
		status string
		cgroup string
		want   bool
	}{
		{"InsideAnotherArea", filtered, otherScope, true},
		{"InsideAnotherAreaWithDeletedScope", filtered, otherDeletedScope, true},
		{"InsideOwnArea", filtered, paneScope, false},
		{"InsideOwnAreaWithDeletedScope", filtered, deletedScope, false},
		{"NoFilterInAnotherAreasScope", noFilter, otherScope, false},
		{"FilterOutsideAnyArea", filtered, session, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			prockit.WriteEntry(t, root, "100", tt.status, tt.cgroup)
			got, err := areaengine.Proc{Root: root}.InsideOtherArea(100, ownKey)
			if err != nil || got != tt.want {
				t.Errorf("InsideOtherArea(100, %q) = %v, %v; want %v, nil", ownKey, got, err, tt.want)
			}
		})
	}

	t.Run("MissingProcess", func(t *testing.T) {
		t.Parallel()
		if _, err := (areaengine.Proc{Root: t.TempDir()}).InsideOtherArea(100, ownKey); err == nil {
			t.Error("InsideOtherArea(100) error = nil; want an error for a process with no directory")
		}
	})
}

// TestProcScopeHoldsProcess covers whether any process sits in a scope of a hub's area.
// It covers the area-hub test built on that too.
func TestProcScopeHoldsProcess(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const key = "lym-hub-0123abcd"
	filtered := prockit.Recording(t, "status-with-filters.txt")
	session := prockit.Recording(t, "cgroup-session-scope.txt")
	paneScope := prockit.Recording(t, "cgroup-area-pane-scope.txt")
	deletedScope := prockit.Recording(t, "cgroup-area-deleted-scope.txt")
	otherScope := prockit.Recording(t, "cgroup-other-area-scope.txt")
	type entry struct {
		name   string
		cgroup string
	}
	tests := []struct {
		name    string
		entries []entry
		want    bool
	}{
		{"PaneScopeOfKey", []entry{{"100", session}, {"200", paneScope}}, true},
		{"OnlyDeletedScope", []entry{{"200", deletedScope}}, false},
		{"ScopeOfAnotherKey", []entry{{"200", otherScope}}, false},
		{"NonNumericEntriesSkipped", []entry{{"self", paneScope}, {"sys", paneScope}}, false},
		{"NoProcesses", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for _, e := range tt.entries {
				prockit.WriteEntry(t, root, e.name, filtered, e.cgroup)
			}
			got, err := areaengine.Proc{Root: root}.ScopeHoldsProcess(key)
			if err != nil || got != tt.want {
				t.Errorf("ScopeHoldsProcess(%q) = %v, %v; want %v, nil", key, got, err, tt.want)
			}
		})
	}

	// The hub of a row with no scope process is a directory of its own, which holds the hub's area switch;
	// the hub of a row with one is the path the recorded scope's key was made from.
	const recordedHub = "/home/u/Code/hub"
	recordedPane := prockit.Recording(t, "cgroup-hubregistry-pane-scope.txt")
	areaHubTests := []struct {
		name     string
		withFile bool
		switchOn bool
		inScope  bool
		want     bool
	}{
		{"AreaFileAndSwitchOn", true, true, false, true},
		{"AreaFileAndSwitchOff", true, false, false, false},
		{"SwitchOnAndNoFile", false, true, false, false},
		{"NoFileAndProcessInPaneScope", false, false, true, true},
		{"NoFileAndNoScopeProcess", false, false, false, false},
	}
	for _, tt := range areaHubTests {
		// A hub with an area file has its switch read with no symbolic link followed, which Linux alone offers.
		if tt.withFile && runtime.GOOS != "linux" {
			continue
		}
		t.Run("IsAreaHub_"+tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			prockit.WriteEntry(t, root, "100", filtered, session)
			hub := recordedHub
			if tt.inScope {
				prockit.WriteEntry(t, root, "200", filtered, recordedPane)
			} else {
				hub = canonicalTempDir(t)
			}
			configDir := t.TempDir()
			if tt.withFile {
				writeTestFile(t, areaengine.AreaFilePath(configDir, areaengine.HubKey(hub)), "shortname: hub\n")
			}
			if tt.switchOn {
				writeTestFile(t, configengine.ConfigFile(fabriclayout.BoltDir(hub), areaengine.ConfigModule), areaengine.EnabledKey+": true\n")
			}
			got, err := areaengine.Proc{Root: root}.NewAreaJudge().IsAreaHub(configDir, hub)
			if err != nil || got != tt.want {
				t.Errorf("IsAreaHub(%q) = %v, %v; want %v, nil", hub, got, err, tt.want)
			}
		})
	}

	t.Run("AreaJudge_JudgesEveryHubByOneReadingOfTheProcesses", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		prockit.WriteEntry(t, root, "100", filtered, session)
		configDir := t.TempDir()
		judge := areaengine.Proc{Root: root}.NewAreaJudge()
		if got, err := judge.IsAreaHub(configDir, canonicalTempDir(t)); err != nil || got {
			t.Fatalf("AreaJudge.IsAreaHub(other hub) = %v, %v; want false, nil", got, err)
		}
		// A process that joins a scope of recordedHub after the judge's one reading is not seen by it.
		prockit.WriteEntry(t, root, "200", filtered, recordedPane)
		if got, err := judge.IsAreaHub(configDir, recordedHub); err != nil || got {
			t.Errorf("AreaJudge.IsAreaHub(%q) = %v, %v; want false, nil", recordedHub, got, err)
		}
		fresh := areaengine.Proc{Root: root}.NewAreaJudge()
		if got, err := fresh.IsAreaHub(configDir, recordedHub); err != nil || !got {
			t.Errorf("new AreaJudge.IsAreaHub(%q) = %v, %v; want true, nil", recordedHub, got, err)
		}
	})

	t.Run("IsAreaHub_AreaFileAndUnreadableSwitchCountsAsOn", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		prockit.WriteEntry(t, root, "100", filtered, session)
		hub := canonicalTempDir(t)
		configDir := t.TempDir()
		writeTestFile(t, areaengine.AreaFilePath(configDir, areaengine.HubKey(hub)), "shortname: hub\n")
		writeTestFile(t, configengine.ConfigFile(fabriclayout.BoltDir(hub), areaengine.ConfigModule), areaengine.EnabledKey+": [\n")
		got, err := areaengine.Proc{Root: root}.NewAreaJudge().IsAreaHub(configDir, hub)
		if err != nil || !got {
			t.Errorf("IsAreaHub(%q) = %v, %v; want true, nil", hub, got, err)
		}
	})
}

// canonicalTempDir returns a new temporary directory with its links resolved.
func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// writeTestFile writes content to path, creating its directory.
func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
