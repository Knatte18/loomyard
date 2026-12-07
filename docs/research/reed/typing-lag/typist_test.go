// typist_test.go holds the study's pane programs.
// The typist echoes each key it reads by redrawing a screen the way Claude Code does.
// The busy program redraws a large screen many times a second, as a working Claude Code session does.
// It also derives the token each typist redraw shows, by which the measurement finds a key's echo.

package typinglag

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

const (
	// typistEnv is the environment variable that runs the test binary as a pane program, named by its value.
	typistEnv = "TYPINGLAG_TYPIST"

	// typistRole and busyRole are the values of typistEnv that run the typist and the busy program.
	typistRole = "typist"
	busyRole   = "busy"

	// busyFrameInterval is the interval between the busy program's frames.
	busyFrameInterval = 25 * time.Millisecond

	// busyLines is the height of the busy program's frame, and busyLineCells the width of each of its lines.
	busyLines     = 50
	busyLineCells = 190

	// busyRunCells is the number of cells between two colour changes on a busy line.
	busyRunCells = 10

	// readyText is drawn in every frame, so the measurement knows the program runs and its frame reached the terminal.
	readyText = "typing-lag ready"

	// tokenLength is the number of letters in a frame's token.
	tokenLength = 6

	// tokenLetterStep is the distance in the alphabet between a token's neighbouring letters.
	tokenLetterStep = 7

	// frameMaxWidth caps the frame's width, as Claude Code's input box does in a wide terminal.
	frameMaxWidth = 120

	// endOfTransmission, Ctrl-D, ends the program.
	endOfTransmission = 0x04

	// syncBegin and syncEnd open and close a synchronized update (mode 2026), which Claude Code wraps each redraw in.
	syncBegin = "\x1b[?2026h"
	syncEnd   = "\x1b[?2026l"

	hideCursor = "\x1b[?25l"
	eraseLine  = "\x1b[2K"
	cursorUp   = "\x1b[1A"
	cursorLeft = "\x1b[G"
)

// tokenFor returns the token of the frame drawn after keys keys: tokenLength distinct letters.
// Every letter differs from the one the frame before showed in the same cell,
// so a terminal multiplexer that skips unchanged cells still writes the whole token.
// Tokens repeat every 26 keys.
func tokenFor(keys int) string {
	token := make([]byte, tokenLength)
	for i := range token {
		token[i] = byte('A' + (keys+i*tokenLetterStep)%26)
	}
	return string(token)
}

// runTypist runs the pane program until its input ends or reads Ctrl-D, and returns the process exit code.
// It puts the terminal in raw mode and draws one frame at start and one after each key it reads.
func runTypist() int {
	stdin := int(os.Stdin.Fd())
	state, err := term.MakeRaw(stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "typist: raw mode: %v\n", err)
		return 1
	}
	defer term.Restore(stdin, state)

	width := frameMaxWidth
	if cols, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
		width = min(width, cols-1)
	}
	var typed []byte
	keys, height := 0, 0
	draw := func() bool {
		frame := typistFrame(width, typed, keys)
		_, err := os.Stdout.Write(redrawFrame(height, frame))
		height = len(frame) + 1
		return err == nil
	}
	if _, err := os.Stdout.WriteString(hideCursor); err != nil || !draw() {
		return 1
	}
	buf := make([]byte, 256)
	for {
		n, err := os.Stdin.Read(buf)
		for _, b := range buf[:n] {
			if b == endOfTransmission {
				return 0
			}
			typed = append(typed, b)
			keys++
			if !draw() {
				return 1
			}
		}
		if err != nil {
			return 0
		}
	}
}

// runBusy runs the busy program until writing to its terminal fails, and returns the process exit code.
// Every busyFrameInterval it redraws a frame busyLines tall whose every line changes, each in many colours.
func runBusy() int {
	ticker := time.NewTicker(busyFrameInterval)
	defer ticker.Stop()
	height := 0
	for frameIndex := 0; ; frameIndex++ {
		frame := make([]string, busyLines)
		for line := range frame {
			var text strings.Builder
			for cell := range busyLineCells {
				if cell%busyRunCells == 0 {
					fmt.Fprintf(&text, "\x1b[38;5;%dm", 16+(frameIndex+line+cell)%216)
				}
				text.WriteByte(byte('a' + (frameIndex+line+cell)%26))
			}
			text.WriteString("\x1b[39m")
			frame[line] = text.String()
		}
		if _, err := os.Stdout.Write(redrawFrame(height, frame)); err != nil {
			return 0
		}
		height = len(frame) + 1
		<-ticker.C
	}
}

// redrawFrame returns the bytes that replace the previous frame with frame.
// The previous frame is prevHeight lines tall, counting the line the cursor ends on.
// It erases the previous frame's lines from the bottom up, then writes frame.
// It wraps both in one synchronized update, as the Ink renderer Claude Code draws with does.
func redrawFrame(prevHeight int, frame []string) []byte {
	var out bytes.Buffer
	out.WriteString(syncBegin)
	for i := range prevHeight {
		out.WriteString(eraseLine)
		if i < prevHeight-1 {
			out.WriteString(cursorUp)
		}
	}
	if prevHeight > 0 {
		out.WriteString(cursorLeft)
	}
	out.WriteString(strings.Join(frame, "\r\n"))
	out.WriteString("\r\n")
	out.WriteString(syncEnd)
	return out.Bytes()
}

// typistFrame returns the lines of the frame drawn after keys keys, for a terminal width columns wide:
// a status line, an input box holding the end of typed, a mode line, and the line holding readyText and the token.
func typistFrame(width int, typed []byte, keys int) []string {
	inner := width - 2
	shown := typed
	if room := inner - 4; len(shown) > room {
		shown = shown[len(shown)-room:]
	}
	padding := inner - 3 - utf8.RuneCount(shown)
	return []string{
		"",
		"\x1b[38;5;174m✻\x1b[39m Thinking… \x1b[2m(esc to interrupt)\x1b[22m",
		"",
		"\x1b[2m╭" + strings.Repeat("─", inner) + "╮\x1b[22m",
		"\x1b[2m│\x1b[22m > " + string(shown) + strings.Repeat(" ", padding) + "\x1b[2m│\x1b[22m",
		"\x1b[2m╰" + strings.Repeat("─", inner) + "╯\x1b[22m",
		"  \x1b[38;5;211m⏵⏵ bypass permissions on\x1b[39m \x1b[2m(shift+tab to cycle)\x1b[22m",
		"  " + readyText + " " + tokenFor(keys),
	}
}
