// Package markdownquote quotes text of any content in markdown, as a fenced block or a code span.
package markdownquote

import "strings"

// minimumFence is the length of the shortest code fence markdown reads.
const minimumFence = 3

// Fence returns a code fence that no line of text can close.
func Fence(text string) string {
	return strings.Repeat("`", max(minimumFence, longestBacktickRun(text)+1))
}

// CodeSpan returns text as a code span that no backtick in text can close.
// A text that starts or ends with a backtick is padded with a space on each side, which markdown strips again.
func CodeSpan(text string) string {
	delimiter := strings.Repeat("`", longestBacktickRun(text)+1)
	if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") {
		text = " " + text + " "
	}
	return delimiter + text + delimiter
}

// longestBacktickRun returns the length of the longest run of consecutive backticks in text.
func longestBacktickRun(text string) int {
	longest, run := 0, 0
	for _, r := range text {
		if r != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	return longest
}
