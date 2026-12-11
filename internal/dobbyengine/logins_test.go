// logins_test.go pins the prime dobby's keep of the hub's logins over fake account reads and a temp state record.
// It pins the due time the renewal is asked for, which accounts post a notice, and that each posts once.

package dobbyengine

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestKeepLogins(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	account := func(name string, endsIn time.Duration) shuttleengine.AccountUsage {
		usage := shuttleengine.AccountUsage{Name: name, LoginStep: "`lym claude login " + name + "`"}
		if endsIn != 0 {
			usage.LoginEndsAt = now.Add(endsIn)
		}
		return usage
	}

	t.Run("AnAccountNearItsReloginIsNoticedOnceAndAgainAfterANewLogin", func(t *testing.T) {
		t.Parallel()
		var renewedFor []time.Time
		accounts := []shuttleengine.AccountUsage{account("A", 47*time.Hour), account("B", 49*time.Hour), account("C", 0), account("D", -time.Hour)}
		var posted []string
		postErr := errors.New("creel down")
		d := &daemon{
			geom: Geometry{WorktreeName: "prime", StatePath: filepath.Join(t.TempDir(), StateFileName)},
			deps: Deps{
				Logins: LoginDeps{
					Accounts: func() ([]shuttleengine.AccountUsage, error) { return accounts, nil },
					Renew: func(due time.Time) error {
						renewedFor = append(renewedFor, due)
						return errors.New("account A was not renewed")
					},
				},
				Notice: func(_ context.Context, line string) error {
					posted = append(posted, line)
					if strings.Contains(line, "account D") {
						return postErr
					}
					return nil
				},
			},
		}
		keep := func(at time.Time) {
			t.Helper()
			if err := d.keepLogins(context.Background(), at); err == nil || !strings.Contains(err.Error(), "account A was not renewed") {
				t.Errorf("keepLogins() at %v = %v; want the renewal's failure", at, err)
			}
		}

		keep(now)
		if want := []time.Time{now.Add(15 * time.Minute)}; !slices.Equal(renewedFor, want) {
			t.Errorf("Renew due times = %v; want %v", renewedFor, want)
		}
		want := []string{
			"[login] the login of account A runs out in 1d 23h, at 2026-12-13T11:00:00Z; way forward: ask the operator to log it in again with `lym claude login A` before then",
			"[login] the login of account D ran out at 2026-12-11T11:00:00Z, so no session runs on it; way forward: ask the operator to log it in again with `lym claude login D`",
		}
		if !slices.Equal(posted, want) {
			t.Errorf("posted = %q; want %q", posted, want)
		}

		// Within the interval nothing runs; past it, A's notice stands and D's failed post is tried again.
		keep(now.Add(time.Minute))
		if len(renewedFor) != 2 || len(posted) != 3 || !strings.Contains(posted[2], "account D") {
			t.Errorf("after a second keep: renewals %v, posted %q; want a second renewal and only D posted again", renewedFor, posted)
		}

		// A new login of A moves its end; once that nears, A is noticed again.
		accounts[0] = account("A", 30*time.Hour)
		keep(now.Add(2 * time.Minute))
		if got := posted[len(posted)-2]; !strings.Contains(got, "account A runs out in") {
			t.Errorf("posted = %q; want A noticed again for its new login end", posted)
		}

		// An end that reads as not known for one keep does not post A again once it reads as before.
		before := len(posted)
		accounts[0] = account("A", 0)
		keep(now.Add(3 * time.Minute))
		accounts[0] = account("A", 30*time.Hour)
		keep(now.Add(4 * time.Minute))
		for _, line := range posted[before:] {
			if strings.Contains(line, "account A") {
				t.Errorf("posted %q after A's end read as not known for one keep; want A not posted again", line)
			}
		}
	})

	t.Run("AFailedAccountReadPostsNothing", func(t *testing.T) {
		t.Parallel()
		var posted []string
		d := &daemon{
			geom: Geometry{WorktreeName: "prime", StatePath: filepath.Join(t.TempDir(), StateFileName)},
			deps: Deps{
				Logins: LoginDeps{Accounts: func() ([]shuttleengine.AccountUsage, error) { return nil, errors.New("unreadable") }},
				Notice: func(_ context.Context, line string) error {
					posted = append(posted, line)
					return nil
				},
			},
		}
		if err := d.keepLogins(context.Background(), now); err == nil {
			t.Error("keepLogins() = nil; want the read's error")
		}
		if len(posted) != 0 {
			t.Errorf("posted = %q; want nothing", posted)
		}
	})
}
