// export_test.go exposes the push round's file names and the walk's bound to the package's external tests.

package gitrepo

// InProcessWalkLimit is the most commits a reachability walk in process visits.
const InProcessWalkLimit = inProcessWalkLimit

// PushRoundLockFileName is the round lock's file name in a repository's common git dir.
const PushRoundLockFileName = pushRoundLockFileName

// PushRoundDirName is the name of the directory in a repository's common git dir that holds queued pushes.
const PushRoundDirName = pushRoundDirName

// MaxRefsPerPush is the most refs one git push of a round sends.
const MaxRefsPerPush = maxRefsPerPush

// RoundRequestSuffix ends the file name of a queued push.
const RoundRequestSuffix = roundRequestSuffix
