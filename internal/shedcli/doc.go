// Package shedcli builds the "lym shed" subtree, whose one verb writes the first seed of a run.
//
// A seed is written only for a recipe this lym knows, and only in a worktree where that recipe's own verbs drive a run.
// The package drives no run itself.
package shedcli
