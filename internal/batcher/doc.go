// Package batcher groups a plan's flat card list into the execution units an implementer runs.
// It offers the Batcher interface, a library of batchifier implementations,
// and Named, the config entry point.
// Batching, meaning how many cards land in one batch and in what grouping, is a standalone step an implementer consumes.
// The plan does not decide it, since a plan-format card carries no batch-membership field.
// No LLM decides it either.
// A batchifier kind is chosen only in this package's registry.
//
// batcher.yaml holds named profiles under profiles:.
// Each profile is a batchifier kind (identity, cost or dag) with that kind's parameters.
// Which profile batches a run is the implementer's own config, not this module's:
// an implementer names one under the ChoiceKey key of its own file, weaver.batch_profile.
// profiles: is a per-name map, keyed by names the operator chooses.
// Any layer may hold it.
// A layer's profiles add to or override the template's by name, each profile merging key by key,
// so a layer holds only the profiles and keys it tunes.
// `lym config batcher --set profiles.<name>.<key>=<value>` sets one key of any profile.
// Named resolves and builds the profile an implementer names;
// LoadProfiles builds every profile, named or not.
// An empty profile name and identity both resolve to the identity batchifier, one card per batch.
// A cost or dag profile's budget must be present and positive;
// max_cards must be at least 2;
// and every weights coefficient must be present, non-negative and known.
// The retired keys are the top-level active, a profile's alone_above, and master_base and startup_context in weights:.
// An error over a retired key wraps ErrRetiredKey.
//
// The template's profiles are these:
//   - wide is the dag batchifier at a larger budget than the other profiles.
//     It uses the start coefficients of a session that inherits a growing context,
//     so it prices each batch at its position,
//     and a batch's start grows by batcher.profiles.wide.weights.batch_growth per finished batch.
//   - cautious is the cost batchifier with the same coefficients at a tighter budget.
//     It is kept for a repo that chooses it.
//   - dag is the dag batchifier with coefficients fitted to cold sessions.
//     It is for an implementer whose every batch is one,
//     so batcher.profiles.dag.weights.batch_growth is zero.
//     Its batches' model calls follow their cards' targets, not their test files or Uses entries.
//
// The estimator predicts a batch's peak context without running it,
// so a cost-model batchifier can keep every batch inside the model's window.
// A SizeSource supplies the worktree facts it weighs, and DiskSizes reads them from a given worktree root.
// A ref that names no file, such as a code symbol under a language with no glyph alphabet, adds no file read.
// A batch's start context is orientation, what its session loads and reads before any card,
// and it grows by batch_growth for every batch ahead of it, so a later batch starts deeper.
// A file two cards share counts once, and adding a card never lowers the peak.
// The coefficients are a Weights value, read from a profile's weights: map in batcher.yaml.
// Each batch records its estimate's components (Breakdown).
//
// The cost-model batchifier is built by NewCost from CostParams.
// It splits the card sequence into the fewest contiguous batches that fit.
// Cards share a batch only inside a contiguous segment of the given order.
// Card order and every forward dependency are therefore kept.
// A one-card segment is always feasible.
// A segment of two or more cards is feasible only when all of these hold:
// it holds at most MaxCards cards;
// its peak context at its own batch position stays within Budget;
// and no card in it renames or deletes a target of an earlier card in it.
// A card over Budget at its position therefore runs alone, as under identity, and nothing halts or warns.
// No threshold value makes the split infeasible.
// The recorded Estimate and Position show it.
// Among the splits with the fewest batches it takes the one whose largest batch peaks lowest.
// Batches therefore come out balanced.
// A remaining tie leaves the last batch shortest.
// Batch takes the number of batches the run executes ahead of its cards,
// so the k-th batch of the result is at position before + k, and a segment's peak depends on the batch it forms.
// Each batch carries the profile name and its peak context at its own position as its estimate.
// The estimate's Breakdown records that position.
//
// The dag batchifier is built by NewDAG from the same CostParams.
// It lets a batch hold cards that are not adjacent in the plan when no edge of the card dependency graph is broken.
// It groups cards that touch the same files or packages, a file a card only uses included.
// An edge runs from an earlier card to a later one in any of these cases:
// the later card uses a ref the earlier one targets;
// the earlier card uses a ref the later one targets;
// both target one ref;
// the later card deletes or renames anything;
// the later card's After field names the earlier one, a dependency no ref need show;
// or either card names a glyph-shaped ref no language of the plan can parse, such as a code symbol under none.
// Such a ref names no file and no member a comparison can place, so an overlap cannot be ruled out,
// and plan order is kept around that card.
// Two equal refs are shared.
// So are two members when one's chain holds the other's.
// So is a member with a file or package ref that covers it.
// The cover and re-sign rules below also make an edge, and they keep the two cards in separate batches.
// No card lands in an earlier batch than a card it depends on, and plan order holds inside a batch.
// A batch of two or more cards keeps to MaxCards and Budget, priced at its own position,
// and a card over Budget runs alone.
// The profile's start coefficients decide whether a batch's start grows with its position.
//
// A card that renames or deletes what an earlier, distinct card targets starts a new batch,
// so a batch's done-check and card gates read a tree that still holds each card's targets.
// A card's targets are its Create, Edit and Delete refs and the new side of each Rename pair;
// its covers are the old side of each Rename pair and its Delete refs.
// A card that names a member an earlier card re-signs also starts a new batch, in addition to the cover rule.
// An earlier card re-signs a member with an Edit arrow under a plan whose language row re-signs members,
// and the naming card names it with that arrow's target's exact string among its Targets or Uses.
// The re-sign is rewritten to the member's minted id only once its batch is recorded.
// The naming card therefore cannot share the batch.
// The rules only add boundaries: they never merge batches, reorder cards or move a card across a dependency,
// and every grouping batchifier applies them.
// The rules' bound is that a file-level old side over-splits from a package-unit target in that file's directory.
// The rules apply only when batches are derived: a batch already begun or done stays as recorded.
package batcher
