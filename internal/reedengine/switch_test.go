// switch_test.go pins the session ordering SwitchClient uses and the exact tmux commands it issues.
// It drives them through the execHook seam of TmuxCmd.
// testSwitchClientVia is a subtest of a verb-family test in verbfamilies_test.go.

package reedengine

import (
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNextSessionID(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		ids     []string
		current string
		next    bool
		want    string
		wantErr bool
	}{
		{name: "Forward", ids: []string{"$0", "$1", "$2"}, current: "$0", next: true, want: "$1"},
		{name: "Backward", ids: []string{"$0", "$1", "$2"}, current: "$2", next: false, want: "$1"},
		{name: "WrapsForward", ids: []string{"$0", "$1", "$2"}, current: "$2", next: true, want: "$0"},
		{name: "WrapsBackward", ids: []string{"$0", "$1", "$2"}, current: "$0", next: false, want: "$2"},
		{name: "NumericOrderAcrossNineAndTen", ids: []string{"$10", "$2", "$9"}, current: "$9", next: true, want: "$10"},
		{name: "NumericOrderBackwardFromTen", ids: []string{"$10", "$2", "$9"}, current: "$10", next: false, want: "$9"},
		{name: "SingleSession", ids: []string{"$4"}, current: "$4", next: true, want: "$4"},
		{name: "CurrentMissing", ids: []string{"$0", "$1"}, current: "$7", next: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := nextSessionID(tt.ids, tt.current, tt.next)
			if (err != nil) != tt.wantErr {
				t.Fatalf("nextSessionID() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				if !strings.Contains(err.Error(), tt.current) {
					t.Errorf("error %q does not name the missing session %q", err, tt.current)
				}
				return
			}
			if got != tt.want {
				t.Errorf("nextSessionID() = %q, want %q", got, tt.want)
			}
		})
	}
}

func testSwitchClientVia(t *testing.T) {
	// The listing is filtered to the sessions that count as reed's everywhere but Windows.
	// It is spelled out here rather than built through listSessionsArgv.
	wantList := []string{"list-sessions", "-f", "#{||:#{!=:#{@lym_tmux_conf_claimed},sourced},#{@lym_reed_session}}", "-F", "#{session_id} #{session_name}"}
	if runtime.GOOS == "windows" {
		wantList = []string{"list-sessions", "-F", "#{session_id} #{session_name}"}
	}
	wantRead := []string{"list-clients", "-F", "#{client_name}\t#{session_id}"}
	tests := []struct {
		name       string
		listing    string
		listErr    error
		clientRows string
		clientsErr error
		next       bool
		wantArgv   [][]string
		wantErr    string
	}{
		{
			name:       "NextAcrossSessions",
			listing:    "$0 alpha\n$2 beta\n$10 gamma\n",
			clientRows: "/dev/pts/3\t$2\n",
			next:       true,
			wantArgv: [][]string{
				wantList,
				wantRead,
				{"switch-client", "-c", "/dev/pts/3", "-t", "$10"},
			},
		},
		{
			name:       "PreviousWraps",
			listing:    "$0 alpha\n$2 beta\n",
			clientRows: "/dev/pts/3\t$0\n",
			next:       false,
			wantArgv: [][]string{
				wantList,
				wantRead,
				{"switch-client", "-c", "/dev/pts/3", "-t", "$2"},
			},
		},
		{
			name:       "StepsFromTheClientsOwnSessionAmongOtherClients",
			listing:    "$0 alpha\n$2 beta\n$10 gamma\n",
			clientRows: "/dev/pts/1\t$10\n/dev/pts/3\t$0\r\n/dev/pts/30\t$2\n",
			next:       true,
			wantArgv: [][]string{
				wantList,
				wantRead,
				{"switch-client", "-c", "/dev/pts/3", "-t", "$2"},
			},
		},
		{
			name:    "OneSessionIsANoOpWithoutSwitchClient",
			listing: "$0 alpha\n",
			next:    true,
			wantArgv: [][]string{
				wantList,
			},
		},
		{
			name:     "UnreachableSocket",
			listErr:  errors.New("no server running"),
			next:     true,
			wantArgv: [][]string{wantList},
			wantErr:  "list sessions",
		},
		{
			name:       "UnknownClient",
			listing:    "$0 alpha\n$1 beta\n",
			clientRows: "/dev/pts/1\t$0\n",
			next:       true,
			wantArgv:   [][]string{wantList, wantRead},
			wantErr:    `no client "/dev/pts/3" is attached`,
		},
		{
			name:       "ClientListingFails",
			listing:    "$0 alpha\n$1 beta\n",
			clientsErr: errors.New("server exited"),
			next:       true,
			wantArgv:   [][]string{wantList, wantRead},
			wantErr:    `read the session of client "/dev/pts/3"`,
		},
		{
			name:       "CurrentSessionMissingFromListing",
			listing:    "$0 alpha\n$1 beta\n",
			clientRows: "/dev/pts/3\t$9\n",
			next:       true,
			wantArgv:   [][]string{wantList, wantRead},
			wantErr:    "$9",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var argv [][]string
			cmd := newTmuxCmdForSocketPath("tmux", "/tmp/sock")
			cmd.execHook = func(capture bool, stdin []byte, args ...string) (string, error) {
				argv = append(argv, slices.Clone(args))
				switch args[0] {
				case "list-sessions":
					return tt.listing, tt.listErr
				case "list-clients":
					return tt.clientRows, tt.clientsErr
				}
				return "", nil
			}

			err := switchClientVia(cmd, "/dev/pts/3", tt.next)

			if tt.wantErr == "" && err != nil {
				t.Fatalf("switchClientVia() error = %v, want nil", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("switchClientVia() error = %v, want it to contain %q", err, tt.wantErr)
			}
			if !slices.EqualFunc(argv, tt.wantArgv, slices.Equal[[]string]) {
				t.Errorf("tmux argv sequence = %v, want %v", argv, tt.wantArgv)
			}
		})
	}
}
