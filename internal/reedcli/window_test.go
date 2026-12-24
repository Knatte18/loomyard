// window_test.go pins the `window` reed verb against a recording launcher seam;
// it opens no window.
// It also tables the decisions of placing a window: its mode, its hub, its title and its retile slug.

package reedcli

import (
	"bytes"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/kwinplace"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWindowPlacementDecisions(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("placementModeFrom", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name                            string
			perTask, placeName, machineMode string
			wantMode, wantFrom              string
		}{
			{"TheInheritingValueNamesTheDesktopKey", beamsetting.WindowPlacementInherit, "", "same",
				"same", "desktop.window_placement of this hub on this machine"},
			{"AnEmptyPlaceNameIsThePrime", "next", "", "same", "next", "beam.window_placement of the prime"},
			{"ANamedPlaceIsNamed", "next", "beam b", "same", "next", "beam.window_placement of beam b"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				mode, from := placementModeFrom(tt.perTask, tt.placeName, tt.machineMode)
				if mode != tt.wantMode || from != tt.wantFrom {
					t.Errorf("placementModeFrom(%q, %q, %q) = %q, %q; want %q, %q",
						tt.perTask, tt.placeName, tt.machineMode, mode, from, tt.wantMode, tt.wantFrom)
				}
			})
		}
	})

	t.Run("windowHubOf", func(t *testing.T) {
		t.Parallel()
		location := &lymcwd.Location{HubPath: "/hub", WorktreeName: "task"}
		tests := []struct {
			name       string
			location   *lymcwd.Location
			resolveErr error
			board      string
			want       *lymcwd.Location
			wantErr    error
		}{
			{"NoWorktree", nil, fs.ErrNotExist, "", nil, nil},
			{"NoHub", location, nil, "", nil, errNoHub},
			{"AHubsWorktree", location, nil, "/hub/board", location, nil},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got, err := windowHubOf(tt.location, tt.resolveErr, tt.board)
				if got != tt.want || !errors.Is(err, tt.wantErr) {
					t.Errorf("windowHubOf(%+v, %v, %q) = %+v, %v; want %+v, %v",
						tt.location, tt.resolveErr, tt.board, got, err, tt.want, tt.wantErr)
				}
			})
		}
	})

	t.Run("windowTitleFallback", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name       string
			resolveErr error
			want       string
			wantOK     bool
		}{
			{"AResolveErrorTakesTheBaseName", fs.ErrNotExist, "plain", true},
			{"AResolvedDirectoryHasNoFallback", nil, "", false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got, ok := windowTitleFallback("/somewhere/plain", tt.resolveErr)
				if got != tt.want || ok != tt.wantOK {
					t.Errorf("windowTitleFallback(%v) = %q, %v; want %q, %v", tt.resolveErr, got, ok, tt.want, tt.wantOK)
				}
			})
		}
	})

	t.Run("retileSlug", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			worktree string
			want     string
		}{
			{"ThePrimesWorktreeIsTheEmptySlug", "prime", ""},
			{"ATasksWorktreeIsItsName", "task", "task"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := retileSlug(tt.worktree, "prime"); got != tt.want {
					t.Errorf("retileSlug(%q, %q) = %q; want %q", tt.worktree, "prime", got, tt.want)
				}
			})
		}
	})
}

// windowCall holds the arguments of one call of the launcher seam.
type windowCall struct {
	dir, title, lymPath string
}

func TestWindowCmd_OpensATerminalAttachedToTheToldWorktree(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const standInLym = "/stand-in/lym"
	const formedTitle = "T7 [ly:P3] task"
	existing := t.TempDir()
	cwd, err := lymcwd.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(cwd, existing)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		args []string
		// openErr is what the launcher seam returns.
		openErr error
		// placeErr is what the window-command seam returns.
		placeErr error
		// placing is whether the launcher seam reports the window as one to place, with handErr from the hand-off.
		placing bool
		handErr error
		// defaultLookup leaves lymBinary nil, so the production lookup runs and refuses the test binary.
		defaultLookup bool
		wantCode      int
		wantTitle     string
		wantCalls     int
		// wantErr must appear in the error envelope;
		// empty means an ok envelope.
		wantErr string
	}{
		{name: "TitleFlag", args: []string{existing, "--title", "t"}, wantTitle: "t", wantCalls: 1},
		{name: "DefaultTitleIsTheFormedTitle", args: []string{existing}, wantTitle: formedTitle, wantCalls: 1},
		{name: "MissingDirectoryRunsNoLauncher", args: []string{filepath.Join(existing, "absent")}, wantCode: 1, wantErr: "absent"},
		{name: "LauncherErrorIsCarried", args: []string{existing}, openErr: errors.New("no terminal window launcher known here"), wantCode: 1, wantTitle: formedTitle, wantCalls: 1, wantErr: "no terminal window launcher"},
		{name: "DefaultLookupRefusesTheTestBinaryAndRunsNoLauncher", args: []string{existing}, defaultLookup: true, wantCode: 1, wantErr: "window: resolve the running lym"},
		{name: "WindowCommandFailureOnlyWarns", args: []string{existing}, placeErr: errors.New("window command failed"), wantTitle: formedTitle, wantCalls: 1},
		{name: "PlacementHandsTheWindowToTheChild", args: []string{existing}, placing: true, wantTitle: formedTitle, wantCalls: 1},
		{name: "HandOffFailureRunsTheWindowCommand", args: []string{existing}, placing: true, handErr: errors.New("no child"), wantTitle: formedTitle, wantCalls: 1},
		// Every seam is told the absolute path, which the checks below compare against.
		{name: "ARelativeDirectoryIsToldOnAsAbsolute", args: []string{relative}, placing: true, handErr: errors.New("no child"), wantTitle: formedTitle, wantCalls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var calls []windowCall
			var placed []string
			// handOff holds the arguments of one call of the hand-off seam.
			type handOff struct {
				lymPath, dir, title string
				pid                 int
				armed               string
			}
			var handed []handOff
			c := &reedCLI{
				openTerminal: func(dir, title, lymPath string) (kwinplace.OpenedWindow, error) {
					calls = append(calls, windowCall{dir, title, lymPath})
					if !tt.placing {
						return kwinplace.OpenedWindow{}, tt.openErr
					}
					return kwinplace.OpenedWindow{PID: 4242, Placed: true, Armed: "armed-plugin"}, tt.openErr
				},
				handPlacement: func(lymPath, dir, title string, pid int, armed string) error {
					handed = append(handed, handOff{lymPath, dir, title, pid, armed})
					return tt.handErr
				},
				placeWindow: func(dir string) error {
					placed = append(placed, dir)
					return tt.placeErr
				},
				windowTitle: func(dir string) string {
					if dir != existing {
						t.Errorf("window title formed for %q; want %q", dir, existing)
					}
					return formedTitle
				},
			}
			if !tt.defaultLookup {
				c.lymBinary = func() (string, error) { return standInLym, nil }
			}
			var out bytes.Buffer

			code := clihelp.Execute(c.windowCmd(), &out, tt.args)

			if code != tt.wantCode {
				t.Fatalf("exit = %d; want %d; output: %s", code, tt.wantCode, out.String())
			}
			if tt.wantErr == "" {
				envelope.RequireOK(t, out.String())
			} else {
				envelope.RequireErr(t, out.String(), tt.wantErr)
			}
			if len(calls) != tt.wantCalls {
				t.Fatalf("launcher calls = %v; want %d", calls, tt.wantCalls)
			}
			wantPlaced := []string{}
			if tt.wantCalls == 1 && tt.openErr == nil && (!tt.placing || tt.handErr != nil) {
				wantPlaced = []string{existing}
			}
			var wantHanded []handOff
			if tt.placing {
				wantHanded = []handOff{{standInLym, existing, formedTitle, 4242, "armed-plugin"}}
			}
			if !slices.Equal(handed, wantHanded) {
				t.Errorf("hand-offs = %v; want %v", handed, wantHanded)
			}
			if !slices.Equal(placed, wantPlaced) {
				t.Errorf("window command runs = %v; want %v, one after each window opened", placed, wantPlaced)
			}
			if tt.wantCalls == 0 {
				return
			}
			if got := calls[0]; got.dir != existing || got.title != tt.wantTitle || got.lymPath != standInLym {
				t.Errorf("launcher call = %+v; want dir %q, title %q and lym path %q", got, existing, tt.wantTitle, standInLym)
			}
			if tt.wantErr == "" && !strings.Contains(out.String(), `"title"`) {
				t.Errorf("output = %q; want it to carry the title", out.String())
			}
		})
	}
}
