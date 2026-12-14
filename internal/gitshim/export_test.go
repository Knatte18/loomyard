// export_test.go exposes the exec of the real git, so a test can fail an in-process call that reaches it.
// It also exposes what a forwarded operation sends, which a test reads without a broker.

package gitshim

// ExecGit is the function a passed call replaces the process with.
var ExecGit = &execGit

var (
	// CommitMessage reads the message a commit was given.
	CommitMessage = commitMessage
	// RequestFor builds the broker's request for one operation.
	RequestFor = requestFor
)
