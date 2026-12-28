// Package shedverbs implements the generic cobra verbs run, step, status, pause and goto.
// Every module that arms a *shedengine.Shed onto a CLI subtree shares them.
// The package owns those verb bodies and nothing else.
// It derives no path of its own, imports no resolver, and never calls os.Getwd or internal/lymcwd;
// every path it touches reaches it through a Spec the arming module fills.
// It imports no <module>cli package, so that a CLI module can import it without a cycle.
// The one resolving import it admits is internal/logger, per the Shed Verb-Set Invariant.
// It reads no environment to classify a caller; the arming module fills Spec.Caller.
//
// A pause holds the processes of run and step; status, pause and goto are an operator's and pass a pause.
// pause requests a pause at the next producer boundary,
// and its --before and --after flags record a stop condition at a producer.
//
// goto takes an optional --why and hands it with the target of a written move to Spec.RecordGoto.
//
// step prints a short envelope by default and writes the full one to its record under Spec.StepsDir.
// The short envelope names that record as "envelope_path", and --full prints the full envelope instead.
// step's refusal-kind vocabulary is closed: busy, unseeded, ownership, bootstrap, producer and interrupted.
// Report an arming error through ReportArmError,
// and a refusal of an --until-stop invocation's own arming through ReportLoopArmError.
// An error wrapped in KindlessRefusal prints a bare error line on step too.
//
// step --until-stop runs one child step after another and prints one envelope at the first stop.
// A recipe arms that loop with a non-empty Spec.Loop.EnvelopePath.
// The loop runs detached,
// but a loop the waiting invocation starts under Spec.Loop.InProcess runs in that invocation's process.
// The loop never re-steps an interrupted step itself.
// --arbiter-attempt <N> names the arbiter attempt a driver's re-launch consumes.
// A loop that stops on a failure leaves a status file that no longer reads running,
// as long as no other holder has the run lock;
// a busy stop, an absent or unreadable status file, the Go driver and a bare step are outside this guarantee.
//
// RunUntilStop and RunGoto are the entries for an in-process driver.
// They take the caller label as an argument where the verbs read Spec.Caller.
// ReadDriverBeat and DriverBeatStale let a reader see from a file
// that a process ran the waiting invocation within DriverBeatStale.
package shedverbs
