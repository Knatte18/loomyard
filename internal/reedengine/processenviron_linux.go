// processenviron_linux.go reads the environment another process started with from /proc.

package reedengine

import (
	"os"
	"strconv"
	"strings"
)

// processEnviron returns the environment the process pid started with, one `NAME=value` string per variable.
func processEnviron(pid int) ([]string, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimRight(string(data), "\x00"), "\x00"), nil
}
