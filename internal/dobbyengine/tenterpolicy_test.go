// tenterpolicy_test.go pins the prime dobby's tenter policy watch over a fake digest and a temp state record.
// It pins when a change posts the approval line, what it records, and how often it reads.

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

// tenterPolicyHarness drives a daemon's tenter policy watch over a fake digest read and a recording notice.
type tenterPolicyHarness struct {
	d *daemon
	// fingerprint and readErr are what each read returns, and reads counts the reads.
	fingerprint string
	readErr     error
	reads       int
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
			},
			Notice: func(_ context.Context, line string) error {
				h.posted = append(h.posted, line)
				return h.postErr
			},
		},
	}
	return h
}

// seen reads the digest the state record holds.
func (h *tenterPolicyHarness) seen(t *testing.T) string {
	t.Helper()
	current, _, err := ReadState(h.d.geom.StatePath)
	if err != nil {
		t.Fatalf("ReadState() = %v; want nil", err)
	}
	return current.TenterPolicy.Fingerprint
}

func TestWatchTenterPolicy(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	t.Run("a changed digest posts the line once and is recorded", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// seen is the digest the state record holds before the read, empty for none.
			seen       string
			read       string
			readErr    error
			postErr    error
			wantPosted bool
			wantSeen   string
			wantErr    bool
		}{
			{name: "TheFirstReadRecordsWithoutAPost", read: "a", wantSeen: "a"},
			{name: "AnUnchangedPolicyPostsNothing", seen: "a", read: "a", wantSeen: "a"},
			{name: "AChangedPolicyPostsAndIsRecorded", seen: "a", read: "b", wantPosted: true, wantSeen: "b"},
			{name: "AFailedPostKeepsTheDigestLastSeen", seen: "a", read: "b", postErr: errors.New("creel down"), wantPosted: true, wantSeen: "a", wantErr: true},
			{name: "TenterOffWatchesNothing", seen: "a", wantSeen: "a"},
			{name: "AFailedReadPostsNothing", seen: "a", readErr: errors.New("unreadable"), wantSeen: "a", wantErr: true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newTenterPolicyHarness(t)
				if tt.seen != "" {
					if err := UpdateState(h.d.geom.StatePath, func(s *State) error {
						s.TenterPolicy.Fingerprint = tt.seen
						return nil
					}); err != nil {
						t.Fatalf("UpdateState() = %v; want nil", err)
					}
				}
				h.fingerprint, h.readErr, h.postErr = tt.read, tt.readErr, tt.postErr
				err := h.d.watchTenterPolicy(context.Background(), now)
				if (err != nil) != tt.wantErr {
					t.Errorf("watchTenterPolicy() = %v; want an error: %v", err, tt.wantErr)
				}
				var wantPosts []string
				if tt.wantPosted {
					wantPosts = []string{tenterPolicyChangeLine}
				}
				if !slices.Equal(h.posted, wantPosts) {
					t.Errorf("posted = %q; want %q", h.posted, wantPosts)
				}
				if got := h.seen(t); got != tt.wantSeen {
					t.Errorf("recorded digest = %q; want %q", got, tt.wantSeen)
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
