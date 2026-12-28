// twoatonce_test.go covers a forget that runs beside another command that writes the machine file.

package machinecli

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestName_ForgetKeepsWhatAnotherCommandWritesMeanwhile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const content = `{"name":"osl46","names":["neve","bergen","osl46"],"id":"id1"}`
	tests := []struct {
		name string
		// args are the other command's, which runs after the forget has read the machine file.
		args          []string
		wantRefused   bool
		wantName      string
		wantNames     []string
		wantForgotten []string
	}{
		{"ASet", []string{"wrk-z9q7"}, false, "wrk-z9q7", []string{"bergen", "osl46", "wrk-z9q7"}, []string{"neve"}},
		{"AnotherForget", []string{"--forget-former", "bergen"}, false, "osl46", []string{"osl46"}, []string{"bergen", "neve"}},
		{"ASetOfTheNameToForget", []string{"neve"}, true, "neve", []string{"bergen", "osl46", "neve"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := machineFileAt(t, content, false)
			machine := seams{path: path, host: "osl46"}
			f := newFakeHubs(hubA)
			f.onHubs = func() {
				if code, envelope := runName(t, machine.deps(newFakeHubs(hubA)), t.TempDir(), tt.args...); code != 0 {
					t.Errorf("the other command: exit %d, envelope %v; want ok", code, envelope)
				}
			}

			code, envelope := runName(t, machine.deps(f), t.TempDir(), "--forget-former", "neve")

			if refused := code != 0; refused != tt.wantRefused {
				t.Errorf("forget exit %d, envelope %v; want refused %v", code, envelope, tt.wantRefused)
			}
			if registered := f.registrationTotal() != 0; registered == tt.wantRefused {
				t.Errorf("forget registered this machine = %v; want %v", registered, !tt.wantRefused)
			}
			file, _, err := machinename.ReadFile(path)
			if err != nil {
				t.Fatalf("ReadFile(%s) error = %v; want nil", path, err)
			}
			if file.Name != tt.wantName || !slices.Equal(file.Names, tt.wantNames) || !slices.Equal(file.Forgotten, tt.wantForgotten) {
				t.Errorf("machine file = name %q, names %v, forgotten %v; want %q, %v, %v",
					file.Name, file.Names, file.Forgotten, tt.wantName, tt.wantNames, tt.wantForgotten)
			}
		})
	}
}
