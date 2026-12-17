// export_test.go exposes to the external tests what a sandbox child keeps and how its end is read.

package sandboxhub

// AgentPolicyEnvNames re-exports the variables the child keeps from the shipped agent policy's env.keep.
var AgentPolicyEnvNames = agentPolicyEnvNames

// ChildStatus re-exports the reading of a child's end, which Run reaches only through a lym child.
var ChildStatus = childStatus
