// sockaddr.go reads the socket address argument of connect, bind and sendto calls and renders it as table text.

package areatrace

import (
	"regexp"
	"strings"
)

var (
	familyPattern    = regexp.MustCompile(`sa_family=(AF_[A-Z0-9_]+)`)
	inetPortPattern  = regexp.MustCompile(`sin_port=htons\((\d+)\)`)
	inetAddrPattern  = regexp.MustCompile(`inet_addr\("([^"]*)"\)`)
	inet6PortPattern = regexp.MustCompile(`sin6_port=htons\((\d+)\)`)
	inet6AddrPattern = regexp.MustCompile(`inet_pton\(AF_INET6, "([^"]*)"`)
)

// sockAddr is the address a socket call names.
// A Unix address holds its path, or its name when abstract; an Internet address holds host and port.
type sockAddr struct {
	family   string
	path     string
	abstract bool
	host     string
	port     string
}

// socketAddress returns the address argument of a connect, bind or sendto call.
// ok is false for any other call and for a call that carries no address.
func socketAddress(c call) (addr sockAddr, ok bool) {
	index := 1
	switch c.name {
	case "connect", "bind":
	case "sendto":
		index = 4
	default:
		return sockAddr{}, false
	}
	if len(c.args) <= index {
		return sockAddr{}, false
	}
	return parseSockAddr(c.args[index])
}

// parseSockAddr reads a printed struct sockaddr such as {sa_family=AF_UNIX, sun_path="/run/bus"}.
func parseSockAddr(arg string) (sockAddr, bool) {
	if !strings.HasPrefix(arg, "{") {
		return sockAddr{}, false
	}
	family := familyPattern.FindStringSubmatch(arg)
	if family == nil {
		return sockAddr{}, false
	}
	addr := sockAddr{family: family[1], host: "?", port: "?"}
	switch addr.family {
	case "AF_UNIX":
		if _, rest, found := strings.Cut(arg, "sun_path="); found {
			addr.abstract = strings.HasPrefix(rest, "@")
			addr.path, _ = unquote(strings.TrimPrefix(rest, "@"))
		}
	case "AF_INET":
		addr.host = firstSubmatch(inetAddrPattern, arg)
		addr.port = firstSubmatch(inetPortPattern, arg)
	case "AF_INET6":
		addr.host = firstSubmatch(inet6AddrPattern, arg)
		addr.port = firstSubmatch(inet6PortPattern, arg)
	}
	return addr, true
}

// firstSubmatch returns the first capture group of the first match of pattern in text, or "?" when there is none.
func firstSubmatch(pattern *regexp.Regexp, text string) string {
	match := pattern.FindStringSubmatch(text)
	if match == nil {
		return "?"
	}
	return match[1]
}

// format renders the address as unix:/path, unix:@name, inet:ADDR:PORT or inet6:[ADDR]:PORT.
// A Unix path goes through renderPath, so that it follows the same rewriting as every other path in the tables.
// Any other family is rendered as other:FAMILY.
func (a sockAddr) format(renderPath func(string) string) string {
	switch a.family {
	case "AF_UNIX":
		if a.abstract {
			return "unix:@" + a.path
		}
		return "unix:" + renderPath(a.path)
	case "AF_INET":
		return "inet:" + a.host + ":" + a.port
	case "AF_INET6":
		return "inet6:[" + a.host + "]:" + a.port
	}
	return "other:" + a.family
}
