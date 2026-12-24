// doc.go carries the package-level doc comment for internal/segmentcolor.

// Package segmentcolor holds lym's closed vocabulary of loom segments and palette colors.
//
// A segment is the loom phase a spawned strand belongs to.
// The segment constants' values are config keys.
// No segment's default color lives here: defaults are config template values.
//
// This package maps the palette to tmux color names.
// A provider's own names for the same colors do not belong here.
//
// Leaf rule: production code imports the standard library only, enforced by leaf_enforcement_test.go.
// See PATTERN-leaf-packages.
package segmentcolor
