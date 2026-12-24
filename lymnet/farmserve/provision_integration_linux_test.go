// provision_integration_linux_test.go drives an installed farm server through a real listener:
// the caller's Go distribution is sent and kept, and the next run uses it.
// It also holds the contract test of the dpkg status reader against this host's status file.

package farmserve

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/farmstart"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// provisioned waits until the farm of paths has answered its Provision, and returns the held farm.
func provisioned(t *testing.T, paths farmlisten.Paths) farmlisten.Farm {
	t.Helper()
	record := farmkit.WaitState(t, paths, func(s farmlisten.State) bool {
		return len(s.Farms) == 1 && (s.Farms[0].Provisioned || s.Farms[0].Down != "")
	})
	return record.Farms[0]
}

func TestProvisionSendsTheCallersGoAndTheNextRunUsesIt(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	dir := t.TempDir()
	goRoot := filepath.Join(dir, "goroot")
	mustDo(t, os.MkdirAll(filepath.Join(goRoot, "bin"), 0o755))
	mustDo(t, os.WriteFile(filepath.Join(goRoot, "bin", "go"), []byte("#!/bin/sh\necho provisioned go\n"), 0o755))
	mustDo(t, os.MkdirAll(filepath.Join(dir, "share", "src"), 0o755))
	mustDo(t, os.WriteFile(filepath.Join(dir, "share", "src", "marker"), []byte("outside the distribution\n"), 0o644))
	// As in Ubuntu's golang package, src is a relative link to a directory outside the distribution.
	mustDo(t, os.Symlink("../share/src", filepath.Join(goRoot, "src")))

	farm := farmkit.ConnectFarm(t, farmstart.Install(t), 1, farmstart.StartFarm, serverAt, func(opts *farmlisten.Options) {
		opts.Toolchain = farmwire.Toolchain{Language: farmwire.LanguageGo, Version: "go1.99.0"}
		opts.Channels = []farmlisten.Channel{farmcaller.ProvisionChannel(
			farmcaller.Provision{Toolchain: opts.Toolchain, Root: goRoot}, netkit.ShippedFarmLanguages())}
	})

	if held := provisioned(t, farm.Paths); held.Down != "" {
		t.Fatalf("the farm is down: %s", held.Down)
	}
	goToolchains := filepath.Join(farm.TestRoot, "toolchains", netdirs.FarmToolchainDirName("go"))
	keptSrc := filepath.Join(goToolchains, "go1.99.0", "src")
	if info, err := os.Lstat(keptSrc); err != nil || !info.IsDir() {
		t.Errorf("Lstat(%s) = %v, %v; want the link's target kept as a directory", keptSrc, info, err)
	}
	staging, err := filepath.Glob(filepath.Join(goToolchains, ".incoming-*"))
	if err != nil || len(staging) != 0 {
		t.Errorf("staging directories = %q, %v; want none left", staging, err)
	}

	lease := leaseOn(t, farm)
	var output bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), sessionDeadline)
	defer cancel()
	request := commandRequest(lease.Answer().Tree, `go && cat "$(dirname "$(command -v go)")/../src/marker"`)
	result, ok, err := lease.Run(ctx, request, noTree, &output)
	if err != nil || !ok || result.ExitCode != 0 || result.Refusal != "" {
		t.Fatalf("Run() = %+v, %v, %v; want a run that exits 0", result, ok, err)
	}
	if got, want := output.String(), "provisioned go\noutside the distribution\n"; !strings.Contains(got, want) {
		t.Errorf("run output = %q; want it to hold %q", got, want)
	}
}

// TestReadInstalledPackagesContract runs the dpkg status reader over this host's status file.
// It finds git, which the recording holds as installed, and dpkg, which every host with a dpkg status holds.
func TestReadInstalledPackagesContract(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	if _, err := os.Stat(netdirs.FarmDpkgStatusFile); errors.Is(err, fs.ErrNotExist) {
		t.Skipf("this host keeps no dpkg status at %s", netdirs.FarmDpkgStatusFile)
	}
	installed, err := readInstalledPackages(netdirs.FarmDpkgStatusFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"dpkg", "git"} {
		if !installed[name] {
			t.Errorf("readInstalledPackages(%s)[%q] = false; want the installed package found", netdirs.FarmDpkgStatusFile, name)
		}
	}
}
