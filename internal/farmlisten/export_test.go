// export_test.go exposes to the external tests the rules that send a farm a toolchain distribution.
// It also exposes the stream the farm is sent and the parser of the toolchain listing.
// It exposes the read of a uv-managed CPython and the read of a uv.lock for a farm target too.
// It exposes the read of an official Node.js distribution's root and of a package-lock.json too.
// It exposes the rustup toolchain kind's version, root and kept entries as well.

package farmlisten

import "github.com/Knatte18/loomyard/internal/farmwire"

// RustupKeepsDistributionEntry reports whether a rustup toolchain directory's entry, a slash path, travels to a farm.
func RustupKeepsDistributionEntry(name string) bool {
	return rustupToolchain{}.keepsDistributionEntry(farmwire.Toolchain{})(name)
}

// NPMLockTarballs returns the tarballs, as `name@version`, that an install on a farm of the architecture arch takes.
// arch is named as Node's process.arch names it, and the tarballs are those of the package-lock.json at root.
func NPMLockTarballs(root, arch string) ([]string, error) {
	tarballs, err := readLockedTarballs(root, arch)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(tarballs))
	for i, tarball := range tarballs {
		names[i] = tarball.name + "@" + tarball.version
	}
	return names, nil
}

var (
	SendsToolchain     = sendsToolchain
	WriteToolchainRoot = writeToolchainRoot
	DotnetRoot         = dotnetRoot
	UVInstallOf        = uvInstallOf
	UVPythonVersion    = uvPythonVersion
	NodeDistRoot       = nodeDistRoot
	RustupRoot         = rustupRoot
	RustupVersion      = rustupVersion
)

// ReachedWheels returns the file names of the wheels that fit a target of each registry package an install reaches.
// The packages are those of the uv.lock at the worktree root's root, keyed `name==version`.
// The target is a Linux machine of the architecture machine, with the CPython of the toolchain version toolchain.
func ReachedWheels(root, toolchain, machine string) (map[string][]string, error) {
	lock, err := readUVLock(root)
	if err != nil {
		return nil, err
	}
	target, err := farmTargetOf(toolchain, machine)
	if err != nil {
		return nil, err
	}
	packages, err := reachedPackages(lock, target)
	if err != nil {
		return nil, err
	}
	wheels := map[string][]string{}
	for _, pkg := range packages {
		key := pkg.name + "==" + pkg.version
		for _, wheel := range pkg.wheels {
			wheels[key] = append(wheels[key], wheel.name)
		}
	}
	return wheels, nil
}

// EvalMarker reports whether marker holds for a target of a Linux machine and a CPython.
// machine is the target's architecture, and toolchain the toolchain version whose CPython it runs.
func EvalMarker(marker, toolchain, machine string) (bool, error) {
	target, err := farmTargetOf(toolchain, machine)
	if err != nil {
		return false, err
	}
	return evalMarker(marker, target)
}
