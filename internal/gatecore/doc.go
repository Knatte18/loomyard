// Package gatecore holds the decisions of `lym gate test` outside the farm as functions from plain facts to a result.
// It decides a call's scope shares and diff bases, and which tests a gate key holds or runs.
// It decides whether a tier starts its tests or reuses a green pass, and how a detached call's front and runner answer.
// It runs no git, starts no process, touches no filesystem and takes no lock,
// so each decision is tested as table rows that build their facts by hand.
// It imports only the standard library.
// The verb that reads the hub converts what it read into a decision's facts, and renders and acts on the result.
package gatecore
