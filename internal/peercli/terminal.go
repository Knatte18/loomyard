// terminal.go asks the operator's yes at a terminal.

package peercli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/Knatte18/loomyard/internal/logger"
)

// confirmPrompt ends the text a verb shows before it changes what this machine grants, and asks for the one yes.
const confirmPrompt = "Go ahead? [y/N] "

// terminalAsk writes text and prompt to stderr, reads one line from in and returns it.
// A closed stdin reads as an empty line.
func terminalAsk(in *bufio.Reader, text, prompt string) (string, error) {
	logger.FlushWarnings()
	if _, err := fmt.Fprint(os.Stderr, text, prompt); err != nil {
		return "", err
	}
	line, err := in.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return line, nil
}

// terminalConfirm asks text with the confirm prompt on in and reports whether the answer is y or yes.
// A closed stdin reads as no.
func terminalConfirm(in *bufio.Reader, text string) (bool, error) {
	line, err := terminalAsk(in, text, confirmPrompt)
	if err != nil {
		return false, err
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}

// stdioIsTerminal reports whether both in and errOut are terminals.
func stdioIsTerminal(in, errOut *os.File) bool {
	return term.IsTerminal(int(in.Fd())) && term.IsTerminal(int(errOut.Fd()))
}
