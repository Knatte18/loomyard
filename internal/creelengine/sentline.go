// sentline.go reads the sender and the body back out of a line typed to a receiver.

package creelengine

import "regexp"

// SentLine is a message's line, a text inject or a reminder, read back from the text a session was given.
type SentLine struct {
	// From is the sender's name; a reminder that lists several messages gives its first sender.
	From string
	// Body is what the sender wrote, empty for a reminder.
	Body string
}

// sentLinePattern matches a line that names its sender: the sender is group 1 and the body group 2.
// What stands between them is a stamp, the reply command or the rest of a reminder.
// None of these holds a colon followed by a space.
var sentLinePattern = regexp.MustCompile(regexp.QuoteMeta(LinePrefix) + ` (?:inject |\d+ unread: )?#\d+ from "([^"]+)"[^:\n]*(?:: ([^\n]*))?`)

// FindSentLine returns the first line in text that names its sender, and false when text holds none.
// The bell and a bare slash command name none.
func FindSentLine(text string) (SentLine, bool) {
	match := sentLinePattern.FindStringSubmatch(text)
	if match == nil {
		return SentLine{}, false
	}
	return SentLine{From: match[1], Body: match[2]}, true
}
