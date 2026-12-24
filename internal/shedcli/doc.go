// Package shedcli builds the "lym shed" subtree.
// It holds, in table.go, the table that maps recipe names to arming functions.
//
// This table of recipe names must stay apart from any table of engine names,
// since a recipe name and an engine name come from disjoint vocabularies.
//
// The table binds a recipe name to an arming function, not to a recipe file path.
// A recipe alone cannot arm a Shed: it needs injected seams and told strings no file can name.
// A recipe is a compiled Go function, never a parsed file.
//
// Every arming function shares one positional-argument contract: at most one argument.
// An addressed run is named by run-id, so no recipe has an argument shape of its own.
package shedcli
