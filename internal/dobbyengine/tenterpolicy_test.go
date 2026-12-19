// tenterpolicy_test.go pins the prime dobby's tenter policy watch over a fake digest, a fake lag and a temp state record.
// It pins when a change posts the approval line and a lag its lag line, what it records, and how often it reads.

package dobbyengine

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// tenterPolicyChangeLine is the change line the harness wires.
const tenterPolicyChangeLine = "approve the policy"

// tenterPolicyHarness drives a daemon's tenter policy watch over a fake digest and lag read and a recording notice.
type tenterPolicyHarness struct {
	d *daemon
	// fingerprint and readErr are what each read returns, and reads counts the reads.
	fingerprint string
	readErr     error
	reads       int
	// lag and lagErr are what each lag read returns.
	lag    string
	lagErr error
	// postErr is what each notice returns, and posted holds the lines noticed.
	postErr error
	posted  []string
}

func newTenterPolicyHarness(t *testing.T) *tenterPolicyHarness {
	t.Helper()
	h := &tenterPolicyHarness{}
	h.d = &daemon{
		geom: Geometry{WorktreeName: "prime", StatePath: filepath.Join(t.TempDir(), StateFileName)},
		deps: Deps{
			TenterPolicy: TenterPolicyDeps{
				Fingerprint: func() (string, error) {
					h.reads++
					return h.fingerprint, h.readErr
				},
				ChangeLine: tenterPolicyChangeLine,
				LagLine:    func() (string, error) { return h.lag, h.lagErr },
			},
			Notice: func(_ context.Context, line string) error {
				h.posted = append(h.posted, line)
				return h.postErr
			},
		},
	}
	return h
}

// seen reads the memory of the policy the state record holds.
func (h *tenterPolicyHarness) seen(t *testing.T) TenterPolicyState {
	t.Helper()
	current, _, err := ReadState(h.d.geom.StatePath)
	if err != nil {
		t.Fatalf("ReadState() = %v; want nil", err)
	}
	return current.TenterPolicy
}

func TestWatchTenterPolicy(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	t.Run("a changed digest or lag posts its line once and is recorded", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// seen is the memory the state record holds before the read, the zero value for none.
			seen      TenterPolicyState
			read      string
			readErr   error
			lag       string
			lagErr    error
			postErr   error
			wantPosts []string
			wantSeen  TenterPolicyState
			wantErr   bool
		}{
			{name: "TheFirstReadRecordsWithoutAPost", read: "a", wantSeen: TenterPolicyState{Fingerprint: "a"}},
			{name: "AnUnchangedPolicyPostsNothing", seen: TenterPolicyState{Fingerprint: "a"}, read: "a", wantSeen: TenterPolicyState{Fingerprint: "a"}},
			{
				name: "AChangedPolicyPostsAndIsRecorded", seen: TenterPolicyState{Fingerprint: "a"}, read: "b",
				wantPosts: []string{tenterPolicyChangeLine}, wantSeen: TenterPolicyState{Fingerprint: "b"},
			},
			{
				name: "AFailedPostKeepsTheDigestLastSeen", seen: TenterPolicyState{Fingerprint: "a"}, read: "b", postErr: errors.New("creel down"),
				wantPosts: []string{tenterPolicyChangeLine}, wantSeen: TenterPolicyState{Fingerprint: "a"}, wantErr: true,
			},
			{name: "TenterOffWatchesNothing", seen: TenterPolicyState{Fingerprint: "a"}, lag: "lags x", wantSeen: TenterPolicyState{Fingerprint: "a"}},
			{name: "AFailedReadPostsNothing", seen: TenterPolicyState{Fingerprint: "a"}, readErr: errors.New("unreadable"), wantSeen: TenterPolicyState{Fingerprint: "a"}, wantErr: true},
			{
				name: "TheFirstReadPostsALag", read: "a", lag: "lags x",
				wantPosts: []string{"lags x"}, wantSeen: TenterPolicyState{Fingerprint: "a", Lag: "lags x"},
			},
			{
				name: "AnUnchangedLagPostsNothing", seen: TenterPolicyState{Fingerprint: "a", Lag: "lags x"}, read: "a", lag: "lags x",
				wantSeen: TenterPolicyState{Fingerprint: "a", Lag: "lags x"},
			},
			{
				name: "AChangedLagPostsAndIsRecorded", seen: TenterPolicyState{Fingerprint: "a", Lag: "lags x"}, read: "a", lag: "lags x and y",
				wantPosts: []string{"lags x and y"}, wantSeen: TenterPolicyState{Fingerprint: "a", Lag: "lags x and y"},
			},
			{
				name: "AChangedPolicyThatLagsPostsBothLines", seen: TenterPolicyState{Fingerprint: "a"}, read: "b", lag: "lags x",
				wantPosts: []string{tenterPolicyChangeLine, "lags x"}, wantSeen: TenterPolicyState{Fingerprint: "b", Lag: "lags x"},
			},
			{
				name: "ALagMadeGoodIsForgotten", seen: TenterPolicyState{Fingerprint: "a", Lag: "lags x"}, read: "b",
				wantPosts: []string{tenterPolicyChangeLine}, wantSeen: TenterPolicyState{Fingerprint: "b"},
			},
			{
				name: "AFailedLagReadStillPostsTheChange", seen: TenterPolicyState{Fingerprint: "a"}, read: "b", lagErr: errors.New("unparsable"),
				wantPosts: []string{tenterPolicyChangeLine}, wantSeen: TenterPolicyState{Fingerprint: "b"}, wantErr: true,
			},
			{
				name: "AFailedLagReadOfAnUnchangedPolicyKeepsTheLagAndFails", seen: TenterPolicyState{Fingerprint: "a", Lag: "lags x"}, read: "a",
				lagErr: errors.New("unparsable"), wantSeen: TenterPolicyState{Fingerprint: "a", Lag: "lags x"}, wantErr: true,
			},
			{
				name: "AFailedLagPostKeepsTheLagLastSeen", seen: TenterPolicyState{Fingerprint: "a", Lag: "lags x"}, read: "a", lag: "lags y",
				postErr: errors.New("creel down"), wantPosts: []string{"lags y"}, wantSeen: TenterPolicyState{Fingerprint: "a", Lag: "lags x"}, wantErr: true,
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newTenterPolicyHarness(t)
				if tt.seen != (TenterPolicyState{}) {
					if err := UpdateState(h.d.geom.StatePath, func(s *State) error {
						s.TenterPolicy = tt.seen
						return nil
					}); err != nil {
						t.Fatalf("UpdateState() = %v; want nil", err)
					}
				}
				h.fingerprint, h.readErr, h.lag, h.lagErr, h.postErr = tt.read, tt.readErr, tt.lag, tt.lagErr, tt.postErr
				err := h.d.watchTenterPolicy(context.Background(), now)
				if (err != nil) != tt.wantErr {
					t.Errorf("watchTenterPolicy() = %v; want an error: %v", err, tt.wantErr)
				}
				if !slices.Equal(h.posted, tt.wantPosts) {
					t.Errorf("posted = %q; want %q", h.posted, tt.wantPosts)
				}
				if got := h.seen(t); got != tt.wantSeen {
					t.Errorf("recorded memory = %+v; want %+v", got, tt.wantSeen)
				}
			})
		}
	})

	t.Run("the policy is read at most once a minute", func(t *testing.T) {
		t.Parallel()
		h := newTenterPolicyHarness(t)
		h.fingerprint = "a"
		for _, after := range []time.Duration{0, 59 * time.Second, time.Minute} {
			if err := h.d.watchTenterPolicy(context.Background(), now.Add(after)); err != nil {
				t.Fatalf("watchTenterPolicy() at +%v = %v; want nil", after, err)
			}
		}
		if h.reads != 2 {
			t.Errorf("reads = %d; want 2, at the start and a minute later", h.reads)
		}
	})
}
