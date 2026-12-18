<!-- This is the one text of the rules every plan card keeps that the plan writer follows and the plan reviewer checks:
     claims read in the code, cards against each other and the overview, what a card deletes or narrows,
     an aggregate goal and a prescribed refusal.
     loom-block-plan-cards includes it with the bare {{template "loom-fragment-card-claims"}},
     and loom-rubric-plan-review includes it under its own finding rule.
     It declares no marker and no engine block. -->

### What every card keeps

- **Claims read in the code.**
  Each claim a card makes about the code is read in the code it names:
  who reads or writes a field or value, through every function on the call chain;
  whether a member is exported or otherwise visible from the package that uses it, and whether a test or seam can reach it from there;
  and which input reaches a branch once every check before it passes.
- **Cards against each other and the overview.**
  No card's rule or claim contradicts another card's, or is made false by another card's change.
  No card breaks a decision of `00-overview.md`, its `## Shared Decisions` included,
  such as a test removal that leaves a branch the overview keeps tested with no test.
- **What a card deletes, empties or narrows.**
  A card that deletes or empties a test file lists in its `**Intent:**` every test the file holds and where each one goes:
  a card that moves it, an existing test that already covers it, or dropped, with the reason.
  The list is made from the whole file, never only the rows the card moves,
  and a test of an unexported member never goes where it cannot reach the member.
  A card that narrows a test's setup states in its `**Intent:**` that every check of the test still holds with the narrower setup,
  each check read, not only the one the card changes.
- **An aggregate goal.**
  When the decision record sets an aggregate goal, such as a net cut of test lines,
  the overview's `## Shared Decisions` states how the cards reach it: the cards that cut, each one's line budget, and the tests the cards keep.
- **A prescribed refusal.**
  A card that prescribes a refusal or guard branch names in its `**Intent:**` the input that reaches it after every upstream check passes.
  It names a test that reaches the refusal only where `## Test economy` gives the refusal a test of its own.
  A propagated raw I/O error, which `refusal-spec.md` exempts as transient, needs no named input and no test.
  A branch that upstream validation already rules out is not prescribed: drop it, or, when it guards an invariant,
  write it as a fail-loud wiring guard in `refusal-spec.md`'s sense, which takes no reaching test.
