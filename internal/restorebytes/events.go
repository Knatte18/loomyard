// events.go sums the proxy events of one measured restore per host.

package restorebytes

import (
	"bufio"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"slices"
)

// NoHost is the host row of the bytes on a connection whose events name no host.
const NoHost = "(no host)"

// maxEventLine bounds one event line, far above the longest event the proxy writes.
const maxEventLine = 1 << 20

// HostBytes is what one host took from a measured restore: the tunnels to it and the bytes sent and received on them.
type HostBytes struct {
	Host        string `json:"host"`
	Connections int    `json:"connections"`
	Sent        int64  `json:"sent_bytes"`
	Received    int64  `json:"received_bytes"`
}

// BudgetEvent is a budget a measured restore passed: its name, its limit and the amount the restore reached.
// Host names the host of a host_bytes budget and the first host past a new_hosts budget, and is empty for any other.
type BudgetEvent struct {
	Budget string `json:"budget"`
	Limit  int64  `json:"limit"`
	Amount int64  `json:"amount"`
	Host   string `json:"host,omitempty"`
}

// Summary is what the proxy events of one measured restore show.
type Summary struct {
	// Hosts holds one row per host, in the order of the hosts' names.
	Hosts []HostBytes
	// Sent is the bytes sent across every host.
	// It excludes the heads of refused requests, which the session_bytes budget also counts.
	Sent int64
	// Refused is the number of requests the proxy refused.
	Refused int
	// Budgets holds each budget passed, in the order of the events.
	Budgets []BudgetEvent
}

// eventLine is the fields of a proxy event the summary reads; it ignores every other field.
type eventLine struct {
	Event    string `json:"event"`
	Conn     uint64 `json:"conn"`
	Host     string `json:"host"`
	BytesOut int64  `json:"bytes_out"`
	BytesIn  int64  `json:"bytes_in"`
	Budget   string `json:"budget"`
	Limit    int64  `json:"limit"`
	Amount   int64  `json:"amount"`
}

// SummarizeEvents reads the proxy events of one start from r, one JSON object per line, and sums them per host.
// A `connect` counts a tunnel of its host.
// A `close` adds its bytes to the host its connection's `connect` names, or to NoHost when none does.
// A `refused` counts a refused request, and a `budget` is kept as it is; every other event counts nowhere.
// It fails on a line that is no JSON object.
func SummarizeEvents(r io.Reader) (Summary, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(nil, maxEventLine)
	var lines []eventLine
	for scanner.Scan() {
		var line eventLine
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			return Summary{}, fmt.Errorf("restorebytes: parse the proxy event %q: %w", scanner.Text(), err)
		}
		lines = append(lines, line)
	}
	if err := scanner.Err(); err != nil {
		return Summary{}, fmt.Errorf("restorebytes: read the proxy events: %w", err)
	}
	hostOf := map[uint64]string{}
	for _, line := range lines {
		if line.Event == "connect" {
			hostOf[line.Conn] = line.Host
		}
	}
	rows := map[string]*HostBytes{}
	rowOf := func(host string) *HostBytes {
		if host == "" {
			host = NoHost
		}
		if rows[host] == nil {
			rows[host] = &HostBytes{Host: host}
		}
		return rows[host]
	}
	var summary Summary
	for _, line := range lines {
		switch line.Event {
		case "connect":
			rowOf(line.Host).Connections++
		case "close":
			row := rowOf(hostOf[line.Conn])
			row.Sent += line.BytesOut
			row.Received += line.BytesIn
			summary.Sent += line.BytesOut
		case "refused":
			summary.Refused++
		case "budget":
			summary.Budgets = append(summary.Budgets, BudgetEvent{Budget: line.Budget, Limit: line.Limit, Amount: line.Amount, Host: line.Host})
		}
	}
	for _, row := range rows {
		summary.Hosts = append(summary.Hosts, *row)
	}
	slices.SortFunc(summary.Hosts, func(a, b HostBytes) int { return cmp.Compare(a.Host, b.Host) })
	return summary, nil
}
