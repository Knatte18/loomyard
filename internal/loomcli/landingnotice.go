// landingnotice.go builds the landing's notice seams:
// the posts to the orch, and the grace after a wake of the machine that holds an outage's notice back.

package loomcli

import (
	"time"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// orchNotice returns the seam that posts one notice as creel mail for the nearest live orch up the beam chain of l.
// The orch is resolved at call time.
// A destination with no orch strand recorded is not an error: the notice is logged instead.
func orchNotice(l *lymcwd.Location) func(line string) error {
	return func(line string) error {
		_, err := orchcli.NotifyParent(l, loomProgram, line)
		return err
	}
}

// landedNotice returns the seam that posts one notice of work the landed run of l leaves the orch.
// The orch is that of the parent of l while its strand is held, else the nearest live one above, else the prime's.
// The mail stays unread for it after l is removed.
// A destination with no orch strand recorded is not an error: the notice is logged instead.
func landedNotice(l *lymcwd.Location) func(line string) error {
	return func(line string) error {
		_, err := orchcli.NotifyParentLasting(l, loomProgram, line)
		return err
	}
}

// wokeRecently returns the seam that reports whether the machine woke within the hub's push notice threshold.
// It reads the sleeps recorded for the prime of the hub of l at call time.
// Sleeps that cannot be read are logged and count as none, and a threshold that cannot be read counts as no grace.
func wokeRecently(l *lymcwd.Location) func() bool {
	return func() bool {
		prime, err := primeOfHub(l)
		if err != nil {
			logger.Warn("loomcli: the hub's prime is unreadable, so no wake of the machine is known", "cause", err)
			return false
		}
		geometry, err := hubgeom.DobbyGeometry(prime, prime.WorktreeName)
		if err != nil {
			logger.Warn("loomcli: the dobby's records are not located, so no wake of the machine is known", "cause", err)
			return false
		}
		record, _, err := dobbyengine.ReadState(geometry.StatePath)
		if err != nil {
			logger.Warn("loomcli: the dobby's state record is unreadable, so no wake of the machine is known", "cause", err)
			return false
		}
		return pauserecord.WokeWithin(pushTimingOf(prime).NoticeAfter, time.Now(), record.Sleeps)
	}
}
