// units_contract_test.go checks that the real systemctl and loginctl still answer as their recordings do.

package farmserve_test

import (
	"context"
	"os/user"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestContract_TheRealSystemctlAnswersAsRecorded(t *testing.T) {
	tiercheck.Require(t, 3)
	t.Parallel()
	ctx := context.Background()
	const unit = "lym-no-such-unit.service"
	live := farmserve.UserUnitsOf(t.TempDir())
	recorded := recordedUnits(t, farmkit.NewSystemd(t))

	want, err := recorded.State(ctx, unit)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := live.State(ctx, unit); err != nil || got != want {
		t.Errorf("State of a missing unit = %+v, %v; want %+v", got, err, want)
	}

	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	output, err := live.Run(ctx, "loginctl", "show-user", account.Username, "--property=Linger")
	if err != nil {
		t.Fatalf("loginctl show-user: %v: %s", err, output)
	}
	if got := strings.TrimSpace(string(output)); got != "Linger=yes" && got != "Linger=no" {
		t.Errorf("loginctl show-user wrote %q; want the recorded Linger=yes or Linger=no", got)
	}
}
