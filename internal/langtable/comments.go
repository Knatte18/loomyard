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

// CommentKinds returns every comment kind.
func CommentKinds() []CommentKind { return kindsOf[CommentKind](commentKindNames) }

// String returns the kind's name in the table file.
func (k CommentKind) String() string { return commentKindNames[k] }
