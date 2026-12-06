// Package loomcore holds the decisions of the `lym loom` verbs as functions from plain facts to a result.
// It runs no git, starts no process, touches no filesystem and takes no lock,
// so each decision is tested as table rows that build their facts by hand.
// It imports only the standard library.
// The verb that reads the hub converts what it read into a decision's facts and acts on the result.
package loomcore
