// failingmessages.go holds how long a message that cannot be handled is retried before it is given up on.

package slackengine

import "time"

// retryWindow is how long a message that cannot be handled is retried;
// after it, the relay answers in Slack and moves past the message.
const retryWindow = 5 * time.Minute

// failingMessages holds when each message that cannot be handled yet first failed, by message key.
// Each message has a retry window of its own, which no other message's failure or success changes.
type failingMessages map[string]time.Time

// messageKey returns the key of the message with timestamp ts in channel.
func messageKey(channel, ts string) string {
	return channel + " " + ts
}

// fail records a failure at now of the message key and reports whether the message is given up on:
// its first failure is at least as old as the retry window.
func (f failingMessages) fail(key string, now time.Time) bool {
	since, failing := f[key]
	if !failing {
		since = now
		f[key] = now
	}
	return now.Sub(since) >= retryWindow
}

// settle forgets the failures of the message key.
func (f failingMessages) settle(key string) {
	delete(f, key)
}
