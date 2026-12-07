// Package areatrace turns the strace output of a whole process tree into tab-separated tables.
// The tables show what each process of the tree asked of the outside world, split by Landlock domain and by study step.
// StraceArgv gives the one strace command line the tables are built for.
// BuildTables reads a raw directory of per-thread trace files plus the step and path lists, and writes the tables.
package areatrace
