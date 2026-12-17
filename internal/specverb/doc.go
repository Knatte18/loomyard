// Package specverb builds a read-only CLI verb that prints one deployed spec.
// A job's rules that several roles share live once, as a spec under `contracts/specs`,
// and each role's text points at the verb that prints it instead of restating the rules.
// The verb reads the hub's copy at call time through `stencilstore`, so a hub's edit of its copy is what it prints.
package specverb
