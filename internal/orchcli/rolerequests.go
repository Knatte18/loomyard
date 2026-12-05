// rolerequests.go reads, from the orch worktree's config, which request mails can reach the orch.
// The role render reads the answer to point only to the on-demand files of those mails.

package orchcli

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchengine"
)

// requestKey is the config key that turns a request mail on: its module and its dotted path in that module.
type requestKey struct {
	module, path string
}

// roleRequestKeys maps each request mail to the key that turns it on.
var roleRequestKeys = map[orchengine.RoleRequest]requestKey{
	orchengine.RequestDiscussionReview: {module: loomengine.MotifModule, path: loomengine.DiscussionReviewAskParentKey},
	orchengine.RequestCodeReview:       {module: loomengine.LoomModule, path: loomengine.CodeReviewAskParentKey},
	orchengine.RequestDriftJudge:       {module: driftengine.ConfigModule, path: driftengine.KeyJudgeAskParent},
	orchengine.RequestRowReached:       {module: loomengine.LoomModule, path: loomengine.NotifyParentOnKey},
}

// roleRequests reports, per request mail, whether it can reach the orch of the worktree at location.
// A mail can when a task's run settings may set its key, since one run may then turn it on.
// It can too when the key is on in the worktree's resolved config.
// A key that does not read counts as on, so a failed read never drops a pointer the orch may need.
func roleRequests(location *lymcwd.Location) map[orchengine.RoleRequest]bool {
	lookup := configreg.SettingLookup(fabricengine.ConfigDirs(location))
	requests := make(map[orchengine.RoleRequest]bool, len(roleRequestKeys))
	for request, key := range roleRequestKeys {
		requests[request] = settablePerTask(key) || keyOn(lookup, key)
	}
	return requests
}

// settablePerTask reports whether a task's run settings may carry key.
// They may unless its module's spec names a hub-only refusal for its top-level key.
func settablePerTask(key requestKey) bool {
	module, ok := configreg.Lookup(key.module)
	if !ok {
		return false
	}
	top, _, _ := strings.Cut(key.path, ".")
	_, hubOnly := module.Spec().HubOnlyWayForward[top]
	return !hubOnly
}

// keyOn reports whether key reads on through lookup: a true boolean or a list naming anything.
// A failed read is logged at Debug and reads on.
func keyOn(lookup func(module, key string) (any, error), key requestKey) bool {
	value, err := lookup(key.module, key.path)
	if err != nil {
		logger.Debug("orch: a request mail's key did not read; the role points to its file", "key", configengine.KeyName(key.module, key.path), "error", err)
		return true
	}
	switch v := value.(type) {
	case bool:
		return v
	case []any:
		return len(v) > 0
	}
	return false
}
