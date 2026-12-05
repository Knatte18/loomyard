// rolerequests_test.go pins that every request mail the role points to reads a registered config key.

package orchcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRoleRequestKeys_NameARegisteredKeyForEveryRequest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, request := range orchengine.RoleRequests() {
		key, ok := roleRequestKeys[request]
		if !ok {
			t.Errorf("roleRequestKeys lacks the request %s", request)
			continue
		}
		if err := configreg.CheckSettingKey(key.module, key.path); err != nil {
			t.Errorf("request %s names %s.%s: %v", request, key.module, key.path, err)
		}
	}
	if len(roleRequestKeys) != len(orchengine.RoleRequests()) {
		t.Errorf("roleRequestKeys holds %d requests; want one per request of orchengine.RoleRequests()", len(roleRequestKeys))
	}
}
