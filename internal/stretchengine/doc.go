// Package stretchengine computes what a hub did in one stretch of time, from records it is handed.
//
// It reads no file and no clock.
// The caller gives it the hub's timing report, landings, event digest and gate run records.
// It also gives the dobbies' logs and the orchs' transcripts.
//
// # The figures
//
//   - The runs that overlap the stretch, landed or not, each with its state.
//   - The stops that held a run in the stretch, by class, with how long they held and who settled them.
//     The time held in the stretch and the time held in all are apart, since a stop can reach past either end.
//     Bounces are left out: the run routed them onward by itself.
//   - The orch's turns that began in the stretch, by what started them.
//     Mail that came during a turn started none.
//     A starter is a label and never holds text a person wrote.
//     A compaction and the reload of skills after it have a starter of their own, whoever typed them.
//   - Per hour, the runs in flight, the stops, the orch's turns and each machine's gate runs, queue and slots held.
//     The runs in flight are the mean of the heartbeats of the hour, summed over the dobbies.
//     A parked run is none of them, since it waits outside the places.
//     A heartbeat also lists runs that take no place, so the figure can be higher than the places in use.
//   - The hours that stand out: a figure far from the median of the hours around it.
//     Only hours that lie whole in the stretch are compared.
//   - The starts a dobby refused or held, and the catch-ups from origin that failed.
//     A hold's end is logged when a start is next let through, so it can count time in which no start waited.
//     A hold with no end logged counts up to the last line of its dobby's log.
//   - The fixes that landed in the stretch, and whether the lym build at its end holds them.
//     That build is the one a dobby last started on, by its log; a log line without a build leaves it unknown.
//     When many of the landings are mapped to no run, the fixes are unknown and a note says so.
//   - The hub's events per class, by how they reached the orch.
//   - The calls the orch recorded: when, what kind and about which entry, never the text of the choice.
//
// A record that is missing, or that starts later than the stretch, gives a note and never a zero to trust.
package stretchengine
