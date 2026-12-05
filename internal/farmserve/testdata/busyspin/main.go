// Command busyspin keeps a thread busy on each processor Go may use until a signal ends it.
// On a loaded machine its threads together can hold a whole core where a single busy thread cannot.
package main

import "runtime"

func main() {
	for range runtime.GOMAXPROCS(0) - 1 {
		go spin()
	}
	spin()
}

// spin keeps its thread busy for good.
func spin() {
	for {
	}
}
