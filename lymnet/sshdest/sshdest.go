// Package sshdest reads the SSH destination of a machine into its user, host and port.
// It imports only the standard library and does no I/O.
package sshdest

import (
	"net/url"
	"strings"
)

const defaultSSHPort = "22"

// Endpoint is the user, host and port an SSH destination names.
type Endpoint struct {
	// User is the login name.
	User string
	// Host is the machine's host name or address.
	Host string
	// Port is the TCP port, 22 when the destination names none.
	Port string
}

// Parse reads an SSH destination of the form ssh://user@host[:port] or user@host.
// The port is 22 when the destination names none.
// It reports false for a destination that names no user or no host.
func Parse(destination string) (Endpoint, bool) {
	rest := strings.TrimPrefix(destination, "ssh://")
	if rest == "" {
		return Endpoint{}, false
	}
	parsed, err := url.Parse("ssh://" + rest)
	if err != nil || parsed.User == nil || parsed.User.Username() == "" || parsed.Hostname() == "" {
		return Endpoint{}, false
	}
	port := parsed.Port()
	if port == "" {
		port = defaultSSHPort
	}
	return Endpoint{User: parsed.User.Username(), Host: parsed.Hostname(), Port: port}, true
}
