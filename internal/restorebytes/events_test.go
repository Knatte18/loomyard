// events_test.go pins how one restore's proxy events sum per host, with the budgets they passed.

package restorebytes_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/restorebytes"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSummarizeEvents_SumsTunnelsPerHost(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		events  string
		want    restorebytes.Summary
		wantErr bool
	}{
		{"NoEvents", "", restorebytes.Summary{}, false},
		{
			"TwoHostsAndABudget",
			`{"time":"2026-12-19T12:00:00Z","start":"s","event":"start","access":"proxy","mode":"log","ports":[443]}
{"time":"2026-12-19T12:00:01Z","start":"s","event":"connect","conn":1,"host":"registry.npmjs.org","port":443,"address":"104.16.0.1:443","route":"untrusted"}
{"time":"2026-12-19T12:00:01Z","start":"s","event":"connect","conn":2,"host":"registry.npmjs.org","port":443,"address":"104.16.0.1:443","route":"untrusted"}
{"time":"2026-12-19T12:00:01Z","start":"s","event":"connect","conn":3,"host":"api.nuget.org","port":443,"address":"13.107.0.1:443","route":"untrusted"}
{"time":"2026-12-19T12:00:02Z","start":"s","event":"budget","conn":3,"budget":"session_bytes","limit":1000,"amount":1200,"enforced":false}
{"time":"2026-12-19T12:00:03Z","start":"s","event":"close","conn":1,"bytes_out":100,"bytes_in":5000,"duration_ms":10}
{"time":"2026-12-19T12:00:03Z","start":"s","event":"close","conn":2,"bytes_out":50,"bytes_in":700,"duration_ms":10}
{"time":"2026-12-19T12:00:03Z","start":"s","event":"close","conn":3,"bytes_out":1050,"bytes_in":9,"duration_ms":10}
{"time":"2026-12-19T12:00:04Z","start":"s","event":"refused","conn":4,"target":"example.com:80","reason":"port 80 is not allowed"}
`,
			restorebytes.Summary{
				Hosts: []restorebytes.HostBytes{
					{Host: "api.nuget.org", Connections: 1, Sent: 1050, Received: 9},
					{Host: "registry.npmjs.org", Connections: 2, Sent: 150, Received: 5700},
				},
				Sent:    1200,
				Refused: 1,
				Budgets: []restorebytes.BudgetEvent{{Budget: "session_bytes", Limit: 1000, Amount: 1200}},
			},
			false,
		},
		{
			"ACloseWithNoConnect",
			`{"event":"close","conn":7,"bytes_out":40,"bytes_in":0}
`,
			restorebytes.Summary{Hosts: []restorebytes.HostBytes{{Host: restorebytes.NoHost, Sent: 40}}, Sent: 40},
			false,
		},
		{"ALineThatIsNoJSON", "not json\n", restorebytes.Summary{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := restorebytes.SummarizeEvents(strings.NewReader(tt.events))
			if (err != nil) != tt.wantErr {
				t.Fatalf("SummarizeEvents() error = %v; want error %v", err, tt.wantErr)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("SummarizeEvents() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
