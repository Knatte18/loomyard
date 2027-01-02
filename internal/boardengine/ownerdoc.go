// ownerdoc.go holds the package documentation's sections on which machine owns what:
// the owners, the machine registry and the holds.

// # Owners
//
// Ownership sits on projects.
// The root project's owner is the board's prime_owner, and a beam project's owner is its owner_machine.
// A task, a grouping project and a note record no owner.
// Owners.OwnershipOf answers who may drive a slug's run:
// the owner it reads as, whether that is another machine, and what `lym adopt` takes to move it.
// It names the last only for a slug another machine owns.
// Owners.Effective resolves the effective owner alone: a beam project's recorded owner, else its parent's owner.
// A slug the board does not hold reads its parent's owner too, so it never reads as owned here for being unknown.
// An owner change is never a scope change, so the run lock lets a run-held entry take it.
// ParentBeam and Board.ParentBeamOf keep the empty slug for the prime, and every owner read and beam verb takes it so.
// The list view prints the prime as RootSubject, `root`, since an empty value reads as no beam.
//
// SetOwners is the only writer that records an owner or the prime owner.
// It pulls the board level with its upstream, writes one commit, and pushes it.
// Without Takeover, it leaves an entry whose effective owner is another machine untouched.
// The exception is an entry whose recorded owner Replace names, which it reports in OwnerWrite.Lost.
// A competing write origin already holds wins the replay of a rejected push.
// An origin that does not answer is ErrOwnerOriginUnreachable,
// and a push a held lock keeps deferring is refused naming `lym board sync`, bar a claim's.
// An upsert payload may carry owner_machine only as the entry's effective owner, which is dropped as a no-op;
// any other value is refused naming `lym adopt`.
// Board.EndBeam is the one other write of an owner: it clears the owner of a beam whose life ends with no landing.
// It does not wait for its push.
// The caller must already have refused a beam another machine owns.
//
// # Machine registry and holds
//
// board.json carries the top-level records `machines` and `holds`, which a load keeps and a save writes back.
// An unknown key inside an entry or a hold survives the rewrite.
// Only boardengine's setters write them, each with a synchronous push.
// Registry.ReadsAsHere is the one comparison of a recorded machine name with this machine.
// RegisterMachine pulls the board level with its upstream and runs Registry.Check before it writes and pushes one commit.
// A registration that already stands commits nothing and waits for no push, so it waits for no other write's push.
// It starts the board's pusher when the board is ahead of origin.
// Check refuses with a *RegistrationError naming the clashing machine and the way forward.
// EnsureIdentity is the one write of the machine id into the machine file, beside `lym machine name`.
//
// Only boardengine's hold setters and a registration that forgets a name write the holds.
// The registration rewrites the forgotten name in this machine's own holds to its current one.
// A hold of another machine stands, and a setter refuses with nothing written, bar an adopt that takes the hold over.
// A refusal is a *HoldRefusal naming the other machine, and the way forward.
// A subject done or off the board has landed and leaves its hold, which stands empty until a check or an adopt.
// A rejected push's replay refuses a commit whole over a hold another machine wrote.
package boardengine
