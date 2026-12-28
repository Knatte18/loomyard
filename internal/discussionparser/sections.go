// sections.go finds the H2 sections of a decision record and the places in them where text is cut or inserted.

package discussionparser

import "strings"

// sectionBounds returns the index of the first line after the H2 heading and the index of the next H2 line.
// The second index is len(lines) when no H2 line follows.
// It returns -1, -1 when the record has no such unfenced heading.
func sectionBounds(lines []string, fenced []bool, heading string) (first, end int) {
	head := -1
	for i, line := range lines {
		if fenced[i] {
			continue
		}
		trimmed := strings.TrimRight(line, " \t\r")
		if head < 0 {
			if trimmed == heading {
				head = i
			}
			continue
		}
		if strings.HasPrefix(trimmed, "## ") {
			return head + 1, i
		}
	}
	if head < 0 {
		return -1, -1
	}
	return head + 1, len(lines)
}

// lastNonBlankEnd returns the index just after the last non-blank line of lines[first:end].
// It returns first when every line there is blank.
func lastNonBlankEnd(lines []string, first, end int) int {
	for end > first && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return end
}

// lineStart returns the byte offset of the line at index in the text that lines were split from at its newlines.
// An index of len(lines) gives the text's length.
func lineStart(lines []string, index int) int {
	offset := 0
	for _, line := range lines[:index] {
		offset += len(line) + 1
	}
	if index == len(lines) {
		// The last line has no newline after it.
		offset--
	}
	return offset
}
