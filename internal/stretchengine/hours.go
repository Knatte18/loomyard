// hours.go splits a stretch into clock hours and tallies the gate per machine.
// It also finds the hours that stand out from the hours around them.

package stretchengine

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/reportengine"
	"github.com/Knatte18/loomyard/internal/runfsm"
)

// Hour is one UTC clock hour of the stretch, cut to it.
type Hour struct {
	Start time.Time `json:"start"`
	// Whole reports whether the whole hour lies in the stretch.
	Whole bool `json:"whole"`
	// RunsInFlight and RunsHalted are nil for an hour with no heartbeat.
	RunsInFlight *float64 `json:"runs_in_flight"`
	RunsHalted   *float64 `json:"runs_halted"`
	Stops        int      `json:"stops"`
	// OrchTurns and OrchSeconds are nil for an hour that ends before the first orch transcript.
	// They are nil for every hour when there is none.
	OrchTurns   *int   `json:"orch_turns"`
	OrchSeconds *int64 `json:"orch_seconds"`
	// Gate is nil for an hour that ends before the first gate record, and for every hour when there is none.
	Gate []GateHost `json:"gate"`
}

// GateHost is what one machine's gate did over some time.
type GateHost struct {
	Host string `json:"host"`
	// Farm reports whether the machine named the CPUs a farm run may use.
	Farm bool `json:"farm"`
	// Runs counts the tier runs and builds that got their slots, and QueueSeconds what they waited for them.
	Runs         int   `json:"runs"`
	QueueSeconds int64 `json:"queue_seconds"`
	// SlotsHeld is the mean number of gate slots held.
	SlotsHeld float64 `json:"slots_held"`
	// CPUsAllowed is the fewest CPUs the farm let a run use, and CPUsOnline how many it had then; zero when not named.
	CPUsAllowed int `json:"cpus_allowed"`
	CPUsOnline  int `json:"cpus_online"`
}

// Outlier is one figure of one hour that lies far from the hours around it.
type Outlier struct {
	Hour   time.Time `json:"hour"`
	Figure string    `json:"figure"`
	Value  float64   `json:"value"`
	// Around is the median of the figure over the hours around.
	Around float64 `json:"around"`
}

// slotsHeldFrom returns when record's run held its slots.
func slotsHeldFrom(record gateslot.RunRecord) time.Time {
	if record.SlotsHeld.IsZero() {
		return record.Start
	}
	return record.SlotsHeld
}

// gateSpan returns the time from when record's run began to wait for its slots to its end.
func gateSpan(record gateslot.RunRecord) reportengine.Interval {
	from := record.WaitStart
	if from.IsZero() {
		from = record.Start
	}
	return reportengine.Interval{From: from, To: record.End}
}

// gateRecordStart returns when the earliest of records began, and the zero time when there is none.
func gateRecordStart(records []gateslot.RunRecord) time.Time {
	var first time.Time
	for _, record := range records {
		first = earliest(first, gateSpan(record).From)
	}
	return first
}

// gateHosts returns what each machine's gate did in window, by machine name.
// A carried tier is left out, since it took no slot and ran nothing.
func gateHosts(records []gateslot.RunRecord, caller string, window reportengine.Interval) []GateHost {
	hosts := map[string]*GateHost{}
	slotTime := map[string]time.Duration{}
	for _, record := range records {
		held := slotsHeldFrom(record)
		began := contains(window, held)
		if record.Carried || (!began && overlap(gateSpan(record), window) == 0) {
			continue
		}
		name := record.HostOr(caller)
		host := hosts[name]
		if host == nil {
			host = &GateHost{Host: name}
			hosts[name] = host
		}
		if began {
			host.Runs++
		}
		if !record.WaitStart.IsZero() {
			host.QueueSeconds += wholeSeconds(overlap(reportengine.Interval{From: record.WaitStart, To: held}, window))
		}
		slotTime[name] += time.Duration(record.Slots) * overlap(reportengine.Interval{From: held, To: record.End}, window)
		if cpus := record.FarmCPUs; cpus.Allowed > 0 {
			host.Farm = true
			if host.CPUsAllowed == 0 || cpus.Allowed < host.CPUsAllowed {
				host.CPUsAllowed, host.CPUsOnline = cpus.Allowed, cpus.Online
			}
		}
	}
	listed := make([]GateHost, 0, len(hosts))
	for name, host := range hosts {
		host.SlotsHeld = oneDecimal(float64(slotTime[name]) / float64(window.To.Sub(window.From)))
		listed = append(listed, *host)
	}
	slices.SortFunc(listed, func(a, b GateHost) int { return cmp.Compare(a.Host, b.Host) })
	return listed
}

// runsPerHeartbeat returns the mean number of runs in flight, and of those halted, over the heartbeats in window.
// The means of the dobbies are summed.
// found is false when no dobby had a heartbeat in window.
func runsPerHeartbeat(dobbies []DobbyLog, window reportengine.Interval) (inFlight, halted float64, found bool) {
	for _, dobby := range dobbies {
		beats, listed, stopped := 0, 0, 0
		for _, entry := range dobby.Entries {
			if entry.Kind != dobbyengine.LogHeartbeat || !contains(window, entry.At) {
				continue
			}
			beats++
			for _, run := range entry.Runs {
				switch runfsm.State(run.State) {
				case runfsm.Parked:
				case runfsm.Halted:
					listed++
					stopped++
				default:
					listed++
				}
			}
		}
		if beats == 0 {
			continue
		}
		found = true
		inFlight += float64(listed) / float64(beats)
		halted += float64(stopped) / float64(beats)
	}
	return inFlight, halted, found
}

// hoursOf returns the clock hours of span, with the stops and turns report already holds.
func hoursOf(in Input, report Report, span reportengine.Interval) []Hour {
	hours := []Hour{}
	firstGate, firstTurn := gateRecordStart(in.Gate), orchRecordStart(in.Orchs)
	for start := span.From.Truncate(time.Hour); start.Before(span.To); start = start.Add(time.Hour) {
		window := reportengine.Interval{From: start, To: start.Add(time.Hour)}
		hour := Hour{Start: start, Whole: overlap(window, span) == time.Hour}
		if window.From.Before(span.From) {
			window.From = span.From
		}
		if window.To.After(span.To) {
			window.To = span.To
		}
		if inFlight, halted, found := runsPerHeartbeat(in.Dobbies, window); found {
			inFlight, halted = oneDecimal(inFlight), oneDecimal(halted)
			hour.RunsInFlight, hour.RunsHalted = &inFlight, &halted
		}
		for _, stop := range report.Stops {
			if stop.At != nil && contains(window, *stop.At) {
				hour.Stops++
			}
		}
		if !firstTurn.IsZero() && window.To.After(firstTurn) {
			turns, seconds := turnTotals(report.Turns, window)
			hour.OrchTurns, hour.OrchSeconds = &turns, &seconds
		}
		if !firstGate.IsZero() && window.To.After(firstGate) {
			hour.Gate = gateHosts(in.Gate, in.Host, window)
		}
		hours = append(hours, hour)
	}
	return hours
}

// turnTotals returns how many of turns began in window, and their seconds.
func turnTotals(turns []Turn, window reportengine.Interval) (count int, seconds int64) {
	for _, turn := range turns {
		if contains(window, turn.Start) {
			count++
			seconds += turn.Seconds
		}
	}
	return count, seconds
}

const (
	// hoursAround is how many hours on each side an hour is compared with.
	hoursAround = 3
	// fewestAround is the fewest hours with a figure that make a comparison.
	fewestAround = 3
	// standOutFactor is how many times larger or smaller than its surroundings a figure stands out.
	standOutFactor = 2
)

// figure is one figure read per hour.
// least is the smallest distance from the surroundings that stands out, which keeps small counts from doing so.
type figure struct {
	name  string
	least float64
	// value returns false for an hour that has no such figure.
	value func(Hour) (float64, bool)
}

// hourFigures returns the figures compared over hours: the hub's own, then four for each machine with a gate.
func hourFigures(hours []Hour) []figure {
	figures := []figure{
		{"runs in flight", 2, func(h Hour) (float64, bool) {
			if h.RunsInFlight == nil {
				return 0, false
			}
			return *h.RunsInFlight, true
		}},
		{"stops", 3, func(h Hour) (float64, bool) { return float64(h.Stops), true }},
		{"orch turns", 10, func(h Hour) (float64, bool) {
			if h.OrchTurns == nil {
				return 0, false
			}
			return float64(*h.OrchTurns), true
		}},
	}
	var hosts []string
	for _, hour := range hours {
		for _, gate := range hour.Gate {
			if !slices.Contains(hosts, gate.Host) {
				hosts = append(hosts, gate.Host)
			}
		}
	}
	slices.Sort(hosts)
	for _, host := range hosts {
		onHost := func(read func(GateHost) float64) func(Hour) (float64, bool) {
			return func(h Hour) (float64, bool) {
				if h.Gate == nil {
					return 0, false
				}
				at := slices.IndexFunc(h.Gate, func(gate GateHost) bool { return gate.Host == host })
				if at < 0 {
					return 0, true
				}
				return read(h.Gate[at]), true
			}
		}
		allowed := onHost(func(g GateHost) float64 { return float64(g.CPUsAllowed) })
		figures = append(figures,
			figure{"gate runs on " + host, 20, onHost(func(g GateHost) float64 { return float64(g.Runs) })},
			figure{"gate queue minutes on " + host, 30, onHost(func(g GateHost) float64 { return oneDecimal(float64(g.QueueSeconds) / 60) })},
			figure{"gate slots held on " + host, 2, onHost(func(g GateHost) float64 { return g.SlotsHeld })},
			figure{"CPUs allowed on " + host, 2, func(h Hour) (float64, bool) {
				value, _ := allowed(h)
				return value, value > 0
			}},
		)
	}
	return figures
}

// standOut returns the figures of whole hours that lie far from the median of the hours around them, oldest hour first.
func standOut(hours []Hour) []Outlier {
	outliers := []Outlier{}
	for _, figure := range hourFigures(hours) {
		for i, hour := range hours {
			value, known := figure.value(hour)
			if !hour.Whole || !known {
				continue
			}
			var around []float64
			for j := max(i-hoursAround, 0); j <= min(i+hoursAround, len(hours)-1); j++ {
				if other, known := figure.value(hours[j]); j != i && hours[j].Whole && known {
					around = append(around, other)
				}
			}
			if len(around) < fewestAround {
				continue
			}
			middle := median(around)
			far := value >= standOutFactor*middle || value*standOutFactor <= middle
			if far && math.Abs(value-middle) >= figure.least {
				outliers = append(outliers, Outlier{Hour: hour.Start, Figure: figure.name, Value: value, Around: oneDecimal(middle)})
			}
		}
	}
	slices.SortStableFunc(outliers, func(a, b Outlier) int { return a.Hour.Compare(b.Hour) })
	return outliers
}

// median returns the median of values, which holds at least one.
func median(values []float64) float64 {
	sorted := slices.Sorted(slices.Values(values))
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	return (sorted[middle-1] + sorted[middle]) / 2
}
