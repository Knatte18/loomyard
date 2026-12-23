// Package helplint measures a repository's command help texts, read from source, against the byte cap it declares.
// It answers for the working tree, uncommitted edits and untracked files included, and builds and runs nothing.
//
// A repository declares its cap by the marker `//lym:help-cap` in the comment of an integer constant.
// The constant may stand in a test file or a production file.
// A repository with no such constant has no cap, and none of its texts is measured.
//
// A help text is the value of a `Long` field in a composite literal of a non-test file, or a value assigned to one.
// A field that a function's parameter fills is measured at each call of that function instead.
// With no call found, it is measured where it is set.
// A value copied from another value's `Long` field is not measured again.
// A text is read as far as its source tells it: literals, constants, concatenations and formatted constants.
// The result of a function with one return statement is read too.
// A variable set in several places counts with the longest text it is set to.
// The part known only at run time counts no byte.
// A text within the cap that could not be read whole is named apart, with the bytes read.
//
// Lint is told the worktree and the extensions of its source files, and resolves no cwd.
package helplint
