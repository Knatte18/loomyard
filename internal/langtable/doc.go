// Package langtable holds lym's language table: one row per language, read from one YAML file embedded in the binary.
// A row holds a language's files facts and gate facts, and names one adapter kind per concern for what data cannot say.
// The package declares each concern's closed set of kinds.
// The package that owns a concern keeps the code behind each kind.
// This package is the table file's sole parser.
// A hub neither overrides a row nor adds one: it names a row through gate.scoper.
// It imports the standard library and the YAML library only.
package langtable
