// annotations.go declares the cobra command annotation keys of this package and the values they take.

package clihelp

// SkipStencilSeedAnnotation is the cobra-annotation key a command sets to decline the root pre-run's stencil-seed pass.
// Declining is all-or-nothing per command: it is for a command that reads no stencils and is expected to stay silent.
// A value other than "true" never opts out, so a "false" cannot silently read as an opt-out.
const SkipStencilSeedAnnotation = "lym.skip-stencil-seed"

// RunProcessAnnotation is the cobra-annotation key a command sets to mark its process as a run's own.
// A pause holds the network calls of such a process and of every lym process it starts;
// those of any other command pass a pause.
// Only the value "true" marks a command.
const RunProcessAnnotation = "lym.run-process"

// WaitingProcessAnnotation is the cobra-annotation key a command sets to mark a process that mostly waits.
// Such a process lets its heap grow less past what it keeps live, trading collector time for memory.
// It writes its heap report on SIGUSR1, where the system has that signal.
// Only the value "true" marks a command.
const WaitingProcessAnnotation = "lym.waiting-process"

// AnnotationEnabled is the value that reads as "on" for every on-or-off annotation key in this package.
const AnnotationEnabled = "true"

// SharedTraceAnnotation is the cobra-annotation key a command sets when a daemon runs it again and again.
// The invocations of such a command that succeed share one trace file a day, and one that fails keeps its own.
// Its value says which invocations share: SharedTracePerCommand or SharedTracePerArgument.
// A path to the command's own trace file in its output can be gone after success,
// and its trace id then finds the lines in the shared file.
const SharedTraceAnnotation = "lym.shared-trace"

// SharedTracePerCommand makes all invocations of the command share one file.
const SharedTracePerCommand = "command"

// SharedTracePerArgument makes the invocations with the same first positional argument share one file.
const SharedTracePerArgument = "argument"

// AudienceAnnotation is the cobra-annotation key an invocable command carries to name who calls it.
// Its value is one of the audience values,
// and the command index lists a command only under the audience it names.
const AudienceAnnotation = "lym.audience"

// AudienceOperator marks a command the operator, or the orch acting for them, runs by hand.
const AudienceOperator = "operator"

// AudienceRole marks a command a spawned role agent runs, named by that role's prompt.
const AudienceRole = "role"

// AudienceInternal marks a command lym itself runs, such as a daemon or a pinned key binding.
const AudienceInternal = "internal"

// Audiences is the closed set of audience values, in index order.
var Audiences = []string{AudienceOperator, AudienceRole, AudienceInternal}

// IndexNoteAnnotation is the cobra-annotation key whose value the command index appends to the command's line,
// after one space.
// The note prints only when the index renders the audience named by the `lym.index-note-audience` annotation;
// a note without that annotation never prints.
const IndexNoteAnnotation = "lym.index-note"

// IndexNoteAudienceAnnotation is the cobra-annotation key naming the only audience whose index prints the command's note.
// The command index prints no note for a command without this annotation.
const IndexNoteAudienceAnnotation = "lym.index-note-audience"
