// terminalinput_windows.go answers for Windows, which records no input time for a pane's terminal.

package reedengine

// terminalInputUntouched reports false for every terminal, since Windows tells nothing about the input a console read.
func terminalInputUntouched(string) (bool, error) {
	return false, nil
}
