// logins.go implements the prime dobby's keep of the hub's account logins.
// It renews, one per keep, the login whose access token runs out first, for the tented sessions that cannot.
// It posts the orch once per account whose login runs out within loginNoticeWithin, so the operator logs it in again.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/durfmt"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

const (
	// loginKeepInterval is the shortest time the dobby lets pass between two keeps of the hub's logins.
	loginKeepInterval = time.Minute
	// loginRenewAhead is how long before an access token expires the keep renews its login.
	// A waiting run inside a tent renews its idle session's login as late as this before its expiry.
	// It then finds the token the keep stored by then.
	loginRenewAhead = 15 * time.Minute
	// loginNoticeWithin is how long before an account's login runs out the orch is told to have the operator log it in.
	loginNoticeWithin = 48 * time.Hour
)

// LoginDeps are the seams of the keep of the hub's account logins.
type LoginDeps struct {
	// Accounts reads the hub's accounts, each with when its login runs out and the step that logs it in again.
	Accounts func() ([]shuttleengine.AccountUsage, error)
	// Renew renews the login of the hub's account whose access token expires first before due, one account per call.
	// It renews nothing while sessions start outside tenter, since they store the logins they renew.
	Renew func(due time.Time) error
}

// LoginsState is the memory of the login notices the dobby posted, which a restarted dobby reads.
type LoginsState struct {
	// Noticed maps the name of each account whose notice went out to the login end the notice named.
	// An account leaves the map once its login end changes or leaves the notice's span, so a new login is noticed anew.
	// An end that reads as not known keeps the account's entry.
	Noticed map[string]time.Time `json:"noticed,omitempty"`
}

// keepLogins renews the hub's login that runs out first and posts the orch the accounts that need a new login.
// It runs at most once every loginKeepInterval, and only on the dobby wired with Deps.Logins.Accounts.
// Renew renews the login whose access token expires first within loginRenewAhead.
// Each account whose login runs out within loginNoticeWithin, or ran out, gets one line.
// The line names the step that logs the account in again.
// An account whose login end is not known gets none.
// It keeps the notice it got, so it is not posted again once its end reads.
// A failed post records nothing, so the next keep posts again; a failed renewal still lets the notices go out.
// It returns the renewal's and the reads' errors joined.
func (d *daemon) keepLogins(ctx context.Context, now time.Time) error {
	keep := d.deps.Logins
	if keep.Accounts == nil || (!d.lastLoginKeep.IsZero() && now.Sub(d.lastLoginKeep) < loginKeepInterval) {
		return nil
	}
	d.lastLoginKeep = now
	var renewErr error
	if keep.Renew != nil {
		renewErr = keep.Renew(now.Add(loginRenewAhead))
	}
	accounts, err := keep.Accounts()
	if err != nil {
		return errors.Join(renewErr, err)
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return errors.Join(renewErr, err)
	}
	noticed := map[string]time.Time{}
	for _, account := range accounts {
		ends := account.LoginEndsAt
		prior, posted := current.Logins.Noticed[account.Name]
		if ends.IsZero() {
			// An end can read as not known for one keep, such as while the credentials file is rewritten.
			if posted {
				noticed[account.Name] = prior
			}
			continue
		}
		if ends.Sub(now) >= loginNoticeWithin {
			continue
		}
		if posted && prior.Equal(ends) {
			noticed[account.Name] = ends
			continue
		}
		if d.post(ctx, loginNoticeLine(account, now)) {
			noticed[account.Name] = ends
		}
	}
	return errors.Join(renewErr, UpdateState(d.geom.StatePath, func(s *State) error {
		s.Logins.Noticed = noticed
		return nil
	}))
}

// loginNoticeLine is the orch's line for account, whose login runs out soon or ran out, as of now.
func loginNoticeLine(account shuttleengine.AccountUsage, now time.Time) string {
	ends := account.LoginEndsAt.UTC().Format(time.RFC3339)
	if !account.LoginEndsAt.After(now) {
		return fmt.Sprintf("[login] the login of account %s ran out at %s, so no session runs on it; way forward: ask the operator to log it in again with %s",
			account.Name, ends, account.LoginStep)
	}
	return fmt.Sprintf("[login] the login of account %s runs out in %s, at %s; way forward: ask the operator to log it in again with %s before then",
		account.Name, durfmt.FormatTwoUnits(account.LoginEndsAt.Sub(now)), ends, account.LoginStep)
}
