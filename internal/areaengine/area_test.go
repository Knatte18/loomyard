// area_test.go covers the names of a hub's area: its hub key, its area file and its scopes.

package areaengine_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestScopeNames covers the names of the supervisor's scope and of each kind of scope.
func TestScopeNames(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const key = "lym-hub-0123abcd"
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"Supervisor", areaengine.SupervisorScope(key), "lym-area-lym-hub-0123abcd.scope"},
		{"Pane", areaengine.Scope(key, areaengine.KindPane, 42), "lym-area-lym-hub-0123abcd-pane-42.scope"},
		{"Run", areaengine.Scope(key, areaengine.KindRun, 7), "lym-area-lym-hub-0123abcd-run-7.scope"},
		{"Attach", areaengine.Scope(key, areaengine.KindAttach, 1234), "lym-area-lym-hub-0123abcd-attach-1234.scope"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.got != tt.want {
				t.Errorf("scope name = %q; want %q", tt.got, tt.want)
			}
		})
	}
}

// TestIsScopeOf covers which names are the whole name of a scope of a hub's area.
func TestIsScopeOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const key = "lym-hub-0123abcd"
	tests := []struct {
		name  string
		scope string
		want  bool
	}{
		{"Supervisor", "lym-area-lym-hub-0123abcd.scope", true},
		{"Pane", "lym-area-lym-hub-0123abcd-pane-42.scope", true},
		{"Run", "lym-area-lym-hub-0123abcd-run-7.scope", true},
		{"Attach", "lym-area-lym-hub-0123abcd-attach-1234.scope", true},
		{"AnotherKey", "lym-area-lym-hub-ffffffff-pane-42.scope", false},
		{"AnotherKeysSupervisor", "lym-area-lym-hub-ffffffff.scope", false},
		{"KeyThatExtendsThisKey", "lym-area-lym-hub-0123abcd-x.scope", false},
		{"KeyThatExtendsThisKeyWithAKind", "lym-area-lym-hub-0123abcd-x-pane-42.scope", false},
		{"UnknownKind", "lym-area-lym-hub-0123abcd-shell-42.scope", false},
		{"NonDecimalPID", "lym-area-lym-hub-0123abcd-pane-4x2.scope", false},
		{"EmptyPID", "lym-area-lym-hub-0123abcd-pane-.scope", false},
		{"MissingSuffix", "lym-area-lym-hub-0123abcd-pane-42", false},
		{"MissingPrefix", "lym-hub-0123abcd-pane-42.scope", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := areaengine.IsScopeOf(tt.scope, key); got != tt.want {
				t.Errorf("IsScopeOf(%q, %q) = %v; want %v", tt.scope, key, got, tt.want)
			}
		})
	}
}

// TestParseScope covers the hub key read from a scope name, and the names that belong to no area.
func TestParseScope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		scope   string
		wantKey string
		wantOK  bool
	}{
		{"Supervisor", "lym-area-lym-hub-0123abcd.scope", "lym-hub-0123abcd", true},
		{"Pane", "lym-area-lym-hub-0123abcd-pane-42.scope", "lym-hub-0123abcd", true},
		{"Run", "lym-area-lym-hub-0123abcd-run-7.scope", "lym-hub-0123abcd", true},
		{"Attach", "lym-area-lym-hub-0123abcd-attach-1234.scope", "lym-hub-0123abcd", true},
		{"UserSessionScope", "session-3.scope", "", false},
		{"UserService", "user@1000.service", "", false},
		{"EmptyKey", "lym-area-.scope", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			gotKey, gotOK := areaengine.ParseScope(tt.scope)
			if gotKey != tt.wantKey || gotOK != tt.wantOK {
				t.Errorf("ParseScope(%q) = %q, %v; want %q, %v", tt.scope, gotKey, gotOK, tt.wantKey, tt.wantOK)
			}
		})
	}
}

// TestAreaFilePath covers the path of a hub's area file under the user's lym config directory.
func TestAreaFilePath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	got := areaengine.AreaFilePath("/home/u/.config/lym", "lym-hub-0123abcd")
	want := "/home/u/.config/lym/area-lym-hub-0123abcd.yaml"
	if got != want {
		t.Errorf("AreaFilePath() = %q; want %q", got, want)
	}
}

// TestHubKey covers a hub's key, the tmux server name of its path.
// The name ends in the first eight hex digits of the path's SHA-256.
func TestHubKey(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	if got, want := areaengine.HubKey("/home/u/Code/hub"), "lym-hub-a54b0b42"; got != want {
		t.Errorf("HubKey(/home/u/Code/hub) = %q; want %q", got, want)
	}
}
