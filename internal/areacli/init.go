// init.go is `lym area init`, which writes a hub's area file in full, once.

package areacli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// initialDeployBranch is the deploy branch a new area file names, which the operator edits for a repository of another.
const initialDeployBranch = "main"

// configDirMode is the mode of the lym config directory when init creates it, since it holds credentials.
const configDirMode = 0o700

// systemDirs are the system directories every new area file grants to read and execute.
var systemDirs = []string{"/usr", "/bin", "/lib", "/lib64", "/etc", "/opt"}

// initCmd returns `lym area init`.
func initCmd() *cobra.Command {
	return verb(&cobra.Command{
		Use:   "init",
		Short: "write the hub's area file, which its area needs",
		Long: `Writes the area file of the hub the working directory lies in: the hub's
shortname and repository, the deploy branch, and the paths an agent may read
and execute, each written only when it exists on this machine.
The area is on once the hub's ` + configengine.KeyName(areaengine.ConfigModule, areaengine.EnabledKey) + ` is on too.
It refuses a hub that already has an area file or an area, and a hub that
holds a local plugin marketplace.`,
		Args: cobra.NoArgs,
	}, clihelp.AudienceOperator, runInit)
}

// runInit writes the area file and reports it.
func runInit(ctx context.Context, out io.Writer, _ []string) int {
	hubPath, err := hubWithoutArea(ctx)
	if err != nil {
		return output.Err(out, err.Error())
	}
	path, err := writeInitialAreaFile(hubPath)
	if err != nil {
		return output.Err(out, err.Error())
	}
	next := fmt.Sprintf("the area is on once %s is on: run `lym config %s --set %s=true` from the prime, then `lym area start`",
		configengine.KeyName(areaengine.ConfigModule, areaengine.EnabledKey), areaengine.ConfigModule, areaengine.EnabledKey)
	return output.Ok(out, map[string]any{"hub": hubPath, "area_file": path, "next": next})
}

// hubWithoutArea answers the hub of the invocation's working directory, and refuses one that is already an area hub.
func hubWithoutArea(ctx context.Context) (string, error) {
	if err := refuseInside(); err != nil {
		return "", err
	}
	cwd, err := canonicalCwd(ctx)
	if err != nil {
		return "", err
	}
	hubPath, found, err := FindAreaHub(cwd)
	if err != nil {
		return "", err
	}
	if found {
		return "", fmt.Errorf("area: %s is already an area hub; way forward: edit the area file by hand, or run `lym area stop` and remove the file, then `lym area init`", hubPath)
	}
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		return "", fmt.Errorf("area: %w; way forward: run it from a worktree of the hub", err)
	}
	return location.HubPath, nil
}

// writeInitialAreaFile writes the first area file of the hub at hubPath and answers its path.
// It refuses a hub that already has one, which its switch may hold off.
func writeInitialAreaFile(hubPath string) (string, error) {
	p, err := placesOf(hubPath)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(p.areaFile()); err == nil {
		return "", fmt.Errorf("area: the hub %s already has the area file %s; way forward: edit the file by hand, or run `lym area stop` and remove the file, then `lym area init`", hubPath, p.areaFile())
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("area: look for the area file %s: %w", p.areaFile(), err)
	}
	m, err := gatherMachine()
	if err != nil {
		return "", err
	}
	file, err := initialAreaFile(hubPath, m)
	if err != nil {
		return "", err
	}
	if err := areaengine.CheckMarketplaces(hubPath, m.marketplaces); err != nil {
		return "", err
	}
	if err := os.MkdirAll(p.configDir, configDirMode); err != nil {
		return "", fmt.Errorf("area: create the lym config directory %s: %w", p.configDir, err)
	}
	if err := areaengine.WriteFile(p.areaFile(), file); err != nil {
		return "", err
	}
	return p.areaFile(), nil
}

// initialAreaFile answers the first area file of the hub at hubPath on the machine m.
// It refuses a hub with no usable shortname record.
func initialAreaFile(hubPath string, m machine) (areaengine.File, error) {
	boltDir := fabriclayout.BoltDir(hubPath)
	shortname, found := fabricengine.ReadShortname(boltDir)
	if !found {
		return areaengine.File{}, fmt.Errorf("area: the hub %s has no usable shortname record %s; way forward: restore the record, then run `lym area init`",
			hubPath, filepath.Join(boltDir, fabriclayout.ShortnameFileName))
	}
	repository, err := hubregistry.RepositoryName(hubPath)
	if err != nil && !errors.Is(err, hubregistry.ErrNoRepository) {
		return areaengine.File{}, err
	}
	exec := slices.Clone(systemDirs)
	exec = append(exec, m.toolchain.Root)
	for _, install := range m.installs {
		exec = append(exec, install.Programs...)
	}
	exec = append(exec, m.lymDir)
	read := []string{m.gitConfigFile, m.gitConfigDir, m.machineRecord}
	for _, dir := range m.marketplaces {
		// An engine's own setup directory holds its login, and the area installs its own plugins.
		inSetup := slices.ContainsFunc(m.installs, func(install shuttleengine.HostInstall) bool { return isWithin(dir, install.ConfigHome) })
		if !inSetup {
			read = append(read, dir)
		}
	}
	return areaengine.File{
		Read:         existing(read),
		Exec:         existing(exec),
		Write:        []string{},
		Connect:      []string{},
		Shortname:    shortname,
		Repository:   repository,
		DeployBranch: initialDeployBranch,
	}, nil
}

// existing answers the paths that exist, each cleaned, sorted and listed once.
func existing(paths []string) []string {
	found := []string{}
	for _, path := range paths {
		if path != "" && ifExists(path) != "" {
			found = append(found, filepath.Clean(path))
		}
	}
	slices.Sort(found)
	return slices.Compact(found)
}
