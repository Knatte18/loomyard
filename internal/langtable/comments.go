// comments.go declares the comment kinds a row may name.

package langtable

// CommentKind names the code that tells a language's comments from its code.
type CommentKind int

// The comment kinds a row may name, each after the language it reads.
// The zero kind reads no comment, so a row with no plan group names it.
const (
	CommentsNone CommentKind = iota
	CommentsGo
	CommentsCSharp
	CommentsPython
	CommentsTypeScript
	CommentsRust
)

// commentKindNames are the comment kinds' names in the table file, indexed by kind.
var commentKindNames = []string{"none", "go", "csharp", "python", "typescript", "rust"}

// CommentKinds returns every comment kind: the names a row may spell, and the kinds a registry must cover.
func CommentKinds() []CommentKind { return kindsOf[CommentKind](commentKindNames) }

// String returns the kind's name in the table file.
func (k CommentKind) String() string { return commentKindNames[k] }
