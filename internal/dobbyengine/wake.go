// wake.go implements how dobby's loop waits between ticks:
// the timer's backoff, and the wakes on a watch event or a pass exit, coalesced to at most one tick a second.

package dobbyengine

import (
	"context"
	"reflect"
	"time"
)

// sleep waits for the next tick: wait, a watch event or the exit of a pass the dobby spawned, whichever comes first.
// It reports whether an event or an exit woke it.
// Wakes are coalesced to at most one tick a second:
// a wake arriving sooner than that after the last tick waits out the rest of the second,
// and every watch event that came meanwhile is dropped; an exit stays for the tick to read.
func (d *daemon) sleep(ctx context.Context, wait time.Duration, events <-chan struct{}) bool {
	woke := d.awaitWake(events, nil)
	if !woke {
		timerCtx, stopTimer := context.WithCancel(ctx)
		timerDone := make(chan struct{})
		go func() {
			defer close(timerDone)
			d.deps.Sleep(timerCtx, wait)
		}()
		woke = d.awaitWake(events, timerDone)
		stopTimer()
		<-timerDone
	}
	if woke {
		if rest := wakeFloor - d.deps.Now().Sub(d.lastTick); rest > 0 {
			d.deps.Sleep(ctx, rest)
		}
		for drained := false; !drained; {
			select {
			case <-events:
			default:
				drained = true
			}
		}
	}
	return woke
}

// awaitWake waits for a watch event or the exit of a pass in flight, and reports whether one came.
// It keeps an exit it receives in the pass's flight, for the next tick to read.
// With a nil timer it only looks and never waits;
// otherwise the timer's close also ends the wait, which then reports false.
func (d *daemon) awaitWake(events, timer <-chan struct{}) bool {
	cases := []reflect.SelectCase{{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(events)}}
	var slugs []string
	for slug, f := range d.flights {
		if !f.ended {
			cases = append(cases, reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(f.exit)})
			slugs = append(slugs, slug)
		}
	}
	if timer == nil {
		cases = append(cases, reflect.SelectCase{Dir: reflect.SelectDefault})
	} else {
		cases = append(cases, reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(timer)})
	}
	chosen, received, ok := reflect.Select(cases)
	switch {
	case chosen == 0:
		return true
	case chosen <= len(slugs):
		slug := slugs[chosen-1]
		var exit PassExit
		if ok {
			exit = received.Interface().(PassExit)
		}
		f := d.flights[slug]
		f.ended, f.result = true, readExit(exit, ok)
		d.flights[slug] = f
		return true
	}
	return false
}

// nextWait returns the timer's next wait given the current one.
// It doubles the current wait up to the idle ceiling while no run is in flight and nothing woke the loop.
// A wake is a watch event or a pass exit.
// On a wake or while a run is in flight it returns zero, which means the probe interval.
func nextWait(current time.Duration, inFlight, woke bool) time.Duration {
	if inFlight || woke {
		return 0
	}
	return min(current*2, idleCeiling)
}
