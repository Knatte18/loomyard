// tentingset.go is the write of `shuttle.tenting` in a hub's default layer.

package hubgeom

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// SetTenting sets the hub's tenting switch to value in the hub's default layer, the one layer the key is taken in.
// The write records why as its reason.
// It writes through a `config shuttle --layer default --set` child of the binary lymBinary resolves.
// The child runs in the anchor of prime, the hub's prime, and the set waits for it.
// A failed write is an error naming the child's first line of output and the way forward.
func SetTenting(prime *lymcwd.Location, value shuttleengine.TentingSwitch, why string, lymBinary func() (string, error)) error {
	exe, err := lymBinary()
	if err != nil {
		return err
	}
	module := shuttleengine.ConfigSpec().Name
	setting := shuttleengine.TentingKey + "=" + value.ConfigValue()
	layer := string(configengine.LayerDefault)
	command := exec.Command(exe, "config", module, "--layer", layer, "--set", setting, "--why", why)
	command.Dir = prime.AnchorPath()
	var combined bytes.Buffer
	command.Stdout = &combined
	command.Stderr = &combined
	// A terminal's interrupt of this process must not cut the write short.
	proc.Detach(command)
	logger.Info("hubgeom: setting the tenting switch", "exe", exe, "args", command.Args[1:], "dir", command.Dir)
	err = command.Run()
	logger.Info("hubgeom: the tenting switch write ended", "output", combined.String(), "err", err)
	if err != nil {
		firstLine, _, _ := strings.Cut(strings.TrimSpace(combined.String()), "\n")
		return fmt.Errorf("%s was not set to %s: %v %s; way forward: run `lym config %s --layer %s --set %s` in %s",
			configengine.KeyName(module, shuttleengine.TentingKey), value.ConfigValue(), err, firstLine, module, layer, setting, command.Dir)
	}
	return nil
}
