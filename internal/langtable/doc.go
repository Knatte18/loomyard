// Package langtable holds lym's language table: one row per language, read from one YAML file embedded in the binary.
// A row holds a language's files facts, gate facts and plan facts.
// It also holds the environment settings every agent session of a hub of the language exports.
// Its tent settings are those a tented start of the hub sets.
// Its tent restore is the command that fetches a project's dependencies.
// It names one adapter kind per concern for what data cannot say.
// A plan names a row by the row's name or by its glyph alphabet's name.
// A row may also own a farm block, or name the row whose block its farm runs use;
// the rows that own one are the farm languages.
// A row may hold a preset: the config keys and values a new hub of the language starts from, module by module.
// Every shipped row holds a machine block: the programs a machine needs for a hub of the language, each with its route.
// The parser accepts a row without one, so a hand-written table stays short.
// The package also owns the form of a Debian package name, which every apt route and farm package is checked against.
// The package declares each concern's closed set of kinds.
// Among them are the counter kinds a gate tier names, whatever row the hub names.
// Beside each it declares the results format the kind's tier sets and the facts tier validation and farm placement read.
// The package that owns a concern keeps the code behind each kind.
// This package is the table file's sole parser.
// A hub neither overrides a row nor adds one: it names a row through gate.scoper.
// It imports the standard library and the YAML library only.
package langtable
