// Package planindex names the code index a plan gate calls, without linking it.
//
// It declares the finding types the plan gates report, ErrQuarryUnavailable and the Index and Delta interfaces.
// It also declares Progress, the callback a plan check names its stages through as they start.
// A package that takes an Index stays free of the C grammars.
package planindex
