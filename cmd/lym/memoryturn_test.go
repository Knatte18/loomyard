// memoryturn_test.go holds the turn the package's most memory-hungry tests take one at a time.
// Their peaks so never stack in one test binary.

package main

import "sync"

// heavyMemoryTurn is held by a test for the span in which it, or a build it spawns, holds the most memory.
// Two such spans at once take the test binary and the processes it starts past the memory limit a test run is held to.
var heavyMemoryTurn sync.Mutex
