// Package testkit is the root of the shared test kits.
//
// Shared test support lives in its own package under internal/testkit/<kit>/, never under the package it fakes.
// It covers builders, fixtures, the scan harness and stand-ins used by two or more packages.
// PATTERN-test-stand-ins admits a stand-in only for something outside the repository;
// a kit that fakes a repository module predates that rule.
// A kit imports only the lowest packages defining the types it fakes.
// scankit imports the standard library only, so every package's tests can import it.
// lymbin, testmain, tmuxkit, llmkit and execkit are the kits exempt from the `os/exec` ban.
// Each is bounded in its own package doc.
// A test builds every command it starts itself, git's aside, through execkit, and polls through pollkit,
// so the cost measurement counts the process and the wait.
// The in-package tests of internal/proc keep os/exec:
// execkit imports costkit, which imports proc, so they cannot import the kit.
// testmain is the entry point every test binary runs through, so it imports few lym packages;
// tmuxkit alone of the kits builds on it.
// A fixture used by one package stays in that package's _test.go files.
// A package an import cycle bars from a kit keeps exactly one local copy.
//
// The network module cannot import these kits and has its own under lymnet/testkit:
// testmain is its test main, tiercheck its tier check and netkit its plain test-support package.
// farmstart is its starter, which starts the farm's programs for tests and alone there may start a process.
// farmkit is its farm kit, which runs the real listener in the test's process.
//
// PATTERN-test-isolation states the rules; enforcement_test.go scans the import rules.
package testkit
