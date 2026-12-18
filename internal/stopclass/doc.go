// Package stopclass holds the stop classes of a run and the one settlement table that decides who settles each.
// Settle takes a class, the halt count at the stop's row and lym's settles of the class there.
// It answers lym, the orch or the operator, with lym's bound for the class, the same at every autonomy level.
//
// The verdict is read in a fixed order:
//
//  1. The operator, when the class's operator case holds: always, or at the third halt at the row and after.
//  2. lym, while lym's settles of the class at the row are within its bound.
//  3. The orch otherwise.
//
// A bound of one grants lym one settle of its own, such as a fresh start or a re-step, per class at the row.
// An unlimited bound marks a wait lym always settles, such as a pause that lifts.
// A bound of zero grants lym no settle from the table:
// either the class has no lym settle,
// or another settler already applies its own rule first and hands on only what it cannot settle.
// Settle then answers the verdict of the stop that settler handed on.
//
// Some cases of the operator column rest on facts no count shows.
// Examples are a driver still dead after the chase and an agent question showing a run cannot finish within its record.
// Settle answers the counted cases alone.
//
// The table decides actions as well as stop classes.
// Its action rows cover the steps around a hub's runs: the board, the config, landings and other hubs.
// What drives a run or settles one of its stops has no row, since it goes the same way at every level.
// Neither has a step a config key decides at every level.
// The levels are halts and full.
// Each action row gives one verdict per level: operator, orch or module.
// Decide is the one reader of a row's verdict for a branch.
// Decide takes a Reading: the level, whether it read, the overrides read with it and the places that did not read.
// A level that did not read answers the row's halts cell, whatever overrides the reading holds.
// An operator may override a cell, but only to a verdict AllowedOverrides lists for it:
// operator or orch on an operator or orch cell, and operator alone on a module cell,
// so an override never gives the autonomy module a step.
// The rows that name the level, end a review, make a feature task or vet an issue take none.
// While a place that may hold overrides did not read, an overridable cell answers the narrowest verdict it allows,
// so an override that did not read is never lost.
// A disallowed override leaves the shipped cell.
// Each row declares its enforcement: "code" where production Go outside the package asks Decide for the row,
// or the shipped file whose rule points the orch or an agent at the table.
// A table renderer shows the declaration beside the row's cells.
// A row may mark its orch cells as reported: the orch takes the action and then reports it to the operator.
// ResolveCells answers each cell as a reading resolves it, with the place of the override or unread place behind it.
// RenderActions renders the resolved action rows as one markdown table.
// It has a column for what enforces each row, and each config key's display name is taken from its caller.
// An overridden cell names the place that set it, and a cell an unread place narrowed names that place.
// OperatorReach answers the channel through which an instruction has the orch put an item to the operator at a reading:
// the board and Slack at full, the orch's pane otherwise.
//
// The package imports only the standard library and does no I/O,
// so every reader of a stop's verdict reads the same table.
package stopclass
