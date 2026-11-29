// recordings_test.go runs kwinplace's placement checks over every recorded session.

package kdekit_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/kdekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRecordings_PassThePlacementChecks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	names, err := kdekit.Names()
	if err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 {
		t.Fatal("kdekit.Names() = none; want the package's recordings")
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rec, err := kdekit.Embedded(name)
			if err != nil {
				t.Fatal(err)
			}
			if rec.Source.Command == "" || rec.Source.Date == "" || rec.Source.Machine == "" || rec.Source.Plasma == "" || rec.Source.KWin == "" {
				t.Errorf("source of %s = %+v; want its command, date, machine and Plasma and KWin versions named", name, rec.Source)
			}
			if err := kdekit.Session(t, name).PreLaunch(true); err != nil {
				t.Errorf("Session(%s).PreLaunch(true) = %v; want nil", name, err)
			}

			noProgram := rec
			noProgram.Programs = maps.Clone(rec.Programs)
			delete(noProgram.Programs, "qdbus6")
			if err := kdekit.SessionOf(name, noProgram).PreLaunch(true); err == nil || !strings.Contains(err.Error(), "qdbus6") {
				t.Errorf("PreLaunch(true) of %s without qdbus6 = %v; want an error naming it", name, err)
			}
			noVariable := rec
			noVariable.Env = maps.Clone(rec.Env)
			delete(noVariable.Env, "KDE_SESSION_VERSION")
			if err := kdekit.SessionOf(name, noVariable).PreLaunch(true); err == nil || !strings.Contains(err.Error(), "KDE_SESSION_VERSION") {
				t.Errorf("PreLaunch(true) of %s without KDE_SESSION_VERSION = %v; want an error naming it", name, err)
			}
		})
	}
}
