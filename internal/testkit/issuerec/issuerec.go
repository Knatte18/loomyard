// Package issuerec holds recordings of what GitHub answers a read of an issue's edits.
//
// Each is the whole body of one GraphQL answer, as GitHub sent it.
// testdata/README.md names the issue, the command and the date of each.
package issuerec

import _ "embed"

// Edited is the answer for an issue with an edited title, body and second comment.
// The title was changed at 2019-11-22T19:00:00Z and the body at 2019-11-22T19:02:00Z.
// The comment was changed at 2019-12-03T20:57:49Z.
//
//go:embed testdata/edited.json
var Edited []byte

// Unedited is the answer for an issue with two comments and no edit.
//
//go:embed testdata/unedited.json
var Unedited []byte

// Missing is the answer for an issue number that does not exist: a null issue with an error of type NOT_FOUND.
//
//go:embed testdata/missing.json
var Missing []byte
