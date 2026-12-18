<!-- This is the rule every gate fixer follows on which failures to leave: those whose fix would change a decision.
     It is one list item, so an includer puts it inside its own list of rules.
     gatefix-fragment-fix-rules includes it for the fixers that change code,
     and the job bodies of the Discussion and plan fixers include it directly.
     It declares no marker and no engine block. -->

- Leave every failure whose fix would add, remove or change a decision, an acceptance criterion, a PATTERN change, a card or a card's scope, or a test's intended assertion, or that needs a choice the decision record, the plan or the card does not make.
  Name each one you leave in your reply, with why.
