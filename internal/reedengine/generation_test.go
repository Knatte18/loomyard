// generation_test.go covers the pane-generation stamp: parsing a display-message answer and the comparison predicates.
// It also holds the script of the listing and probe answers a recorded session is classified by.

package reedengine

import (
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep pins the generation answer parser: a well-formed answer, trimmed whitespace, and an error for an empty, short, long, blank-field or tmux absent-session answer; its covering tests run this code without asserting it
func TestParsePaneGeneration(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		out     string
		want    PaneGeneration
		wantErr bool
	}{
		{
			name: "a well-formed answer",
			out:  "$0|2569636|1787043918\n",
			want: PaneGeneration{SessionName: "svc", TmuxSessionID: "$0", ServerPID: "2569636", Created: "1787043918"},
		},
		{
			name: "surrounding whitespace is trimmed",
			out:  "  $3|17|99  ",
			want: PaneGeneration{SessionName: "svc", TmuxSessionID: "$3", ServerPID: "17", Created: "99"},
		},
		{
			name:    "an empty answer is an error, never a zero stamp",
			out:     "",
			wantErr: true,
		},
		{
			name:    "too few fields is an error",
			out:     "$0|2569636",
			wantErr: true,
		},
		{
			name:    "too many fields is an error",
			out:     "$0|2569636|1787043918|extra",
			wantErr: true,
		},
		{
			name:    "a blank field is an error, since a partial stamp would mismatch every future probe",
			out:     "$0||1787043918",
			wantErr: true,
		},
		{
			// tmux 3.6 answers a -t target that names no session with exit 0 and empty session-scoped fields.
			// The server-global #{pid} is still filled.
			// The parser rejects that answer, and the orphan check reads the rejection as the session being gone.
			name:    "tmux's own absent-session answer is an error, which is how absence is detected",
			out:     "|2912080|",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parsePaneGeneration("svc", tt.out)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parsePaneGeneration(%q) error = %v; wantErr %v", tt.out, err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if got != tt.want {
				t.Errorf("parsePaneGeneration(%q) = %+v; want %+v", tt.out, got, tt.want)
			}
		})
	}
}

//testtiming:keep pins Recorded and SameIncarnation: a renamed session is the same incarnation, a different session id, server pid or creation time is not; its covering tests run this code without asserting it
func TestPaneGeneration_RecordedAndSameIncarnation(t *testing.T) {
	tiergate.Require(t, 0)
	base := PaneGeneration{SessionName: "svc", TmuxSessionID: "$0", ServerPID: "100", Created: "5"}

	if (PaneGeneration{}).Recorded() {
		t.Error("(PaneGeneration{}).Recorded() = true; want false")
	}
	if !base.Recorded() {
		t.Error("base.Recorded() = false; want true")
	}

	tests := []struct {
		name  string
		other PaneGeneration
		want  bool
	}{
		{"identical", base, true},
		{
			name:  "a renamed session is still the same incarnation",
			other: PaneGeneration{SessionName: "svc-renamed", TmuxSessionID: "$0", ServerPID: "100", Created: "5"},
			want:  true,
		},
		{
			name:  "a different session on the same server is not",
			other: PaneGeneration{SessionName: "svc", TmuxSessionID: "$1", ServerPID: "100", Created: "5"},
			want:  false,
		},
		{
			name:  "the same session id on a reborn server is not",
			other: PaneGeneration{SessionName: "svc", TmuxSessionID: "$0", ServerPID: "200", Created: "5"},
			want:  false,
		},
		{
			name:  "the same session id and server with a different creation time is not",
			other: PaneGeneration{SessionName: "svc", TmuxSessionID: "$0", ServerPID: "100", Created: "6"},
			want:  false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := base.SameIncarnation(tt.other); got != tt.want {
				t.Errorf("base.SameIncarnation(%+v) = %v; want %v", tt.other, got, tt.want)
			}
		})
	}
}

// TestClassifyRecordedSession pins the three stages that classify a recorded session:
// whether it needs a look, whether the listing holds it, and what its identity probe answered.
func TestClassifyRecordedSession(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	recorded := PaneGeneration{SessionName: "svc", TmuxSessionID: "$0", ServerPID: "100", Created: "5"}

	needed := []struct {
		name     string
		recorded string
		want     bool
	}{
		{"an empty name needs no look", "", false},
		{"the engine's own name needs no look", "worktree", false},
		{"another name needs one", "svc", true},
	}
	for _, tt := range needed {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := recordedSessionToProbe(PaneGeneration{SessionName: tt.recorded}, "worktree"); got != tt.want {
				t.Errorf("recordedSessionToProbe(%q) = %v; want %v", tt.recorded, got, tt.want)
			}
		})
	}

	listings := []struct {
		name    string
		listed  string
		listErr error
		want    bool
	}{
		{"an errored listing lists nothing", "svc\n", errors.New("no server"), false},
		{"a listing holding the name", "other\nsvc\n", nil, true},
		{"a sibling worktree the name prefixes is not it", "svc-2\n", nil, false},
		{"an empty listing", "", nil, false},
	}
	for _, tt := range listings {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := recordedSessionListedOn(tt.listed, tt.listErr, recorded); got != tt.want {
				t.Errorf("recordedSessionListedOn(%q, %v) = %v; want %v", tt.listed, tt.listErr, got, tt.want)
			}
		})
	}

	probes := []struct {
		name     string
		probed   PaneGeneration
		probeErr error
		want     recordedSessionVerdict
	}{
		{"a probe error leaves it unidentifiable", PaneGeneration{}, errors.New("boom"), recordedSessionUnidentifiable},
		{"another incarnation is absent", PaneGeneration{SessionName: "svc", TmuxSessionID: "$1", ServerPID: "100", Created: "5"}, nil, recordedSessionAbsent},
		{"the same incarnation is live", recorded, nil, recordedSessionLive},
	}
	for _, tt := range probes {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := classifyProbedSession(recorded, tt.probed, tt.probeErr); got != tt.want {
				t.Errorf("classifyProbedSession(%+v, %v) = %v; want %v", tt.probed, tt.probeErr, got, tt.want)
			}
		})
	}
}

// unprobeableSession is the answer that marks a session as listed but unable to answer the identity probe.
// It models a transport failure: one tmux round trip fails on an otherwise healthy server.
// An empty answer is a probe error, which is what a failed round trip produces.
const unprobeableSession = ""

// answerGenerations scripts list-sessions with the session names in answersBySessionName.
// It scripts display-message with each session's own generation answer.
// A session absent from the map models a recorded session that no longer exists: it is absent from both answers.
// A session mapped to unprobeableSession is listed but does not answer.
func answerGenerations(f *fakeTmux, answersBySessionName map[string]string) {
	names := make([]string, 0, len(answersBySessionName))
	for name := range answersBySessionName {
		names = append(names, name)
	}
	sort.Strings(names)

	f.answer("list-sessions", strings.Join(names, "\n")+"\n", nil)
	f.answerFunc("display-message", func(args []string) (string, error) {
		target := args[len(args)-2]
		out, ok := answersBySessionName[strings.TrimSuffix(strings.TrimPrefix(target, "="), ":")]
		if !ok {
			// tmux 3.6 answers an absent session with exit 0 and empty session-scoped fields,
			// not an error; #{pid} is server-global and still fills.
			return "|4321|", nil
		}
		return out, nil
	})
}
