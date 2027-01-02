// slotsdoc.go holds the package documentation's sections on the gate slots:
// how a tier takes them, what `lym gate status` shows of them and when a call runs inside an enclosing run's slot.

// # Slots
//
// A tier first takes the slots it asks for, under a holder that names the tier.
// It releases them before the next tier.
// A farm attempt takes a farm lease of its own in place of the local slots,
// and its one local rerun takes a local lease of its own.
// The wait of a call that runs in this process has no cap and ends when the slots free.
// An interrupt cancels the wait and exits 128 plus the signal number.
// A tier with `slots: all` holds every slot and waits behind the pool's drain.
// On a farm it has the farm to itself, so it goes there only when it is `manual: true` and the call names no gate key.
// The holder carries the call's slot priority, read once before the first tier.
// A call whose worktree's run holds a live parent lock of the hub waits first.
// A `card` or `batch` call waits next, and every other call last.
// A parent lock store that cannot be read is logged and reads as no lock held.
// Bound: no timeout caps a tier's hold of its slots as a whole.
// The hold spans the tier's build step when the tier opts into it and is the first of the call to run it.
// When that build crashed, the hold also spans its one rerun after the rerun delay.
// Each build run is under the build's own `timeout_min`.
// It goes on through the tier's attempt, its one rerun after the rerun delay and its budget re-run.
// Each of the three runs under its own `gate.tiers.<tier>.timeout_min`.
// The build step takes no slots of its own.
// Outside a hub the tiers run unslotted.
//
// `lym gate status` reads the pool of the hub that contains the working directory and changes nothing.
// It answers an ok envelope with `in_hub`, the pool's `slots` count, `draining`, `held`, `waits` and `farm`.
// `held` has one entry per held slot, oldest first, each with its `host`, which is this machine's name.
// `waits` has one entry per live wait record of the worktree, each with its `host`:
// the farm's machine for a run queued on the farm, else this machine's name.
// `queued_seconds_last_hour` adds up how long the hub's ended runs waited for slots in the last hour.
// It counts the waits on this machine and on farms.
// `alone` in `farm` names the run of any peer that has the farm to itself, or waits to, with its expected end.
// Outside every hub it answers `in_hub: false` and nothing held.
//
// # Inheritance
//
// The slot variable gateslot.InheritEnv may name a held slot of the pool.
// The slot counts only when the pid in its holder record is the call's own process or an ancestor of it.
// The run then goes inside that slot without acquiring,
// so a verify command that calls `lym gate test` cannot deadlock.
// A slot another process now holds is not inherited,
// so a process that outlived the run which set the variable takes a slot of its own.
// Bound: a forged variable naming a slot an ancestor holds runs unslotted inside that holder's slot.
// The standing agent deny refuses an agent command that names the variable.
// An operator shell or a script that hides the name is outside the bound.
//
// The prebuilt-binary variable is set or stripped on every path,
// so a forged value never reaches a gated run and can mislead only an ungated raw run.
package gatecli
