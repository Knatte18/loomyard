// unknown_test.go tests the round trip of the keys a type holds itself.

package jsonkeep_test

import (
	"testing"

	"github.com/Knatte18/lymnet/jsonkeep"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestUnknownMembersSurviveARoundTrip(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	known := map[string]bool{"title": true}
	tests := []struct {
		name string
		// read is the object the unknown members come from, encoded the known part they are added to.
		read, encoded, want string
	}{
		{"KnownKeyInAnotherCase", `{"Title":"T","zz":9007199254740993}`, `{"title":"U"}`, `{"title":"U","zz":9007199254740993}`},
		{
			"QuotesBracketsAndEscapedKeys",
			` { "zz\u005fesc" : 1 , "title" : "T" , "zz_b" : "q\"}],x" , "zz_a" : {"s":["q\"}],x",{"t":"\\}],"}]} } `,
			`{"title":"T"}`,
			`{"title":"T","zz_a":{"s":["q\"}],x",{"t":"\\}],"}]},"zz_b":"q\"}],x","zz_esc":1}`,
		},
		{"NoKnownMember", `{"zz":1}`, `{}`, `{"zz":1}`},
		{"NoUnknownMember", `{"title":"T"}`, `{"title":"T"}`, `{"title":"T"}`},
		{"Null", `null`, `{"title":""}`, `{"title":""}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := jsonkeep.AppendUnknown([]byte(tt.encoded), jsonkeep.UnknownMembers([]byte(tt.read), known))
			if err != nil || string(got) != tt.want {
				t.Errorf("AppendUnknown() = %s, %v; want %s, nil", got, err, tt.want)
			}
		})
	}
}
