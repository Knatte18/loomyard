// Package langtable holds lym's language table: one row per language, read from one YAML file embedded in the binary.
// A row holds a language's files facts, gate facts and plan facts.
// Among the files facts are the build folders that work only in the place they were built in.
// A row names the launchers and options by which a test run typed by hand is known.
// Its test forms are the patterns by which a test, a skip and an assertion are found in the language's source.
// It also holds the environment settings every agent session of a hub of the language exports.
// Beside them it names the skills that serve the language alone.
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
// A row lists the counter kinds that read its language's test runners, and no two rows list one.
// No row lists a kind of no language, which reads the run of any command.
// Beside each it declares the results format the kind's tier sets and the facts for tier validation and farm placement.
// It declares there too whether a passing run names a project that ran no test.
// The code behind each kind is outside this package.
// This package is the table file's sole parser.
// A hub neither overrides a row nor adds one.
// It lists its rows in gate.languages, and a tier of a hub of several names its own through gate.tiers.<tier>.scoper.
// It imports the standard library and the YAML library only.
package langtable
