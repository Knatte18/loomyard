// Package testreach finds the test functions a diff adds or changes, and counts the tests of each side's packages.
// A change to a helper in a package's test files changes the tests of the package that reach it by name.
// A change to a helper in a helper package its caller names changes the tests that reach it through an import.
// It runs no git: a caller hands it the file contents of each side it compares.
package testreach
