// hostload.go says how a load is read around a budget re-run, and from which load its timings stop counting.
// A machine busy with other work slows every test it runs, so a timing taken on it depends on that load.

package gatecli

import "context"

// hostLoadProbe returns the share, from 0 to 1, of the time of the CPUs this process may use that was busy just now.
// A probe also reports 0 when no load could be measured.
type hostLoadProbe func(ctx context.Context) float64

// loadedHostBusyShare is the busy share of the time of the CPUs a run may use at which its timings stop counting.
// Past it, the tests had at most half of them, so wall time measures what held the rest as much as the tests themselves.
const loadedHostBusyShare = 0.5
