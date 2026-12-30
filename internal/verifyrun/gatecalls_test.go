// gatecalls_test.go covers which lines run outside a tent, since a wrong yes runs an agent's code unconfined.

package verifyrun

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestOnlyALineOfGateCallsAloneRunsOutsideATent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for line, want := range map[string]bool{
		"lym gate test --wait ./x":                              true,
		"lym gate test ./x -- -run 'TestA|TestB'":               true,
		`lym gate test ./x -- -run "A;B" && lym gate red-first`: true,
		"lym gate test ./x\n":                                   true,
		"lym gate test -C sub ./x":                              false,
		"lym gate test '-C' sub ./x":                            false,
		"lym gate test -vC sub ./x":                             false,
		"lym gate test --dir=sub ./x":                           false,
		"lym gate test --card -- -C sub":                        false,
		"lym gate run-detached dir":                             false,
		"lym gate test ./x #'\n./script #'":                     false,
		"lym gate test # \\\n./script":                          false,
		`lym gate test ${X:=\$\(./script\)} ${X@P}`:             false,
		"go test ./x":                                           false,
		"lym gate test ./x && go test ./y":                      false,
		"lym gate test ./x; ./script":                           false,
		"lym gate test ./x & ./script":                          false,
		"lym gate test ./x || ./script":                         false,
		"lym gate test ./x\n./script":                           false,
		"lym gate test $(./script)":                             false,
		"lym gate test \"$(./script)\"":                         false,
		"lym gate test `./script`":                              false,
		"lym gate test ./x > ~/.profile":                        false,
		`lym gate test $'\'' ; ./script #'`:                     false,
		`lym gate test \' ; ./script #'`:                        false,
		"PATH=. lym gate test ./x":                              false,
		"lym gate test ./x &&":                                  false,
		"lym board list":                                        false,
		"":                                                      false,
	} {
		if got := HoldsOnlyGateCalls(line); got != want {
			t.Errorf("HoldsOnlyGateCalls(%q) = %v; want %v", line, got, want)
		}
	}
}
