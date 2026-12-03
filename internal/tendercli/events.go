// events.go records a hold and the lifting of one in the hub's event record.
// It also holds the --why flag those verbs take.

package tendercli

import (
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

const (
	// whyFlag names the flag that carries the reason of a call.
	whyFlag = "why"
	// whyFlagHelp is the help text of whyFlag.
	whyFlagHelp = "the reason for this call, recorded in the hub's event record"
)

// recordSettle records that the calling session settled the stop of the run slug in the hub of location.
// A failed append is logged by the record and never fails the verb.
func recordSettle(location *lymcwd.Location, slug, what, why string) {
	boardengine.RecordEvents(fabriclayout.BoardDir(location.HubPath), hubevents.Draft{
		Actor: hubevents.ActorFromEnv(),
		Entry: hubevents.Entry{Slug: slug},
		Kind:  hubevents.KindSettle,
		What:  what,
		Why:   why,
	})
}

// slugHeld reports whether a live pause entry of slug's own scope is a hold.
// A pause record that cannot be read reads as no hold.
func slugHeld(location *lymcwd.Location, slug string) bool {
	geometry, err := hubgeom.PauseGeometry(location)
	if err != nil {
		return false
	}
	record, err := pauserecord.Read(geometry.RecordPath)
	if err != nil {
		return false
	}
	for _, entry := range record.Live {
		if entry.Scope == slug && entry.HoldReason != "" {
			return true
		}
	}
	return false
}
