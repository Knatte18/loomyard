// export_test.go exposes to the external tests how a sandbox child's end is read.

package sandboxhub

// ChildStatus re-exports the reading of a child's end, which is otherwise reached only through a lym child.
var ChildStatus = childStatus
