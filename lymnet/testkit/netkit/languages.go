// languages.go holds the named sets of farm language facts for tests.

package netkit

import (
	"regexp"

	"github.com/Knatte18/lymnet/farmlang"
)

// The names of the sets of farm language facts.
const (
	shippedSetName = "shipped"
	nodeSetName    = "node"
)

// FarmLanguageSets returns every named set of farm language facts, keyed by its name.
func FarmLanguageSets() map[string]farmlang.Table {
	return map[string]farmlang.Table{
		shippedSetName: ShippedFarmLanguages(),
		nodeSetName:    NodeFarmLanguage(),
	}
}

// ShippedFarmLanguages returns the facts of every farm language a shipped farm runs.
func ShippedFarmLanguages() farmlang.Table {
	table := farmlang.Table{
		{
			Name:           "go",
			Toolchain:      farmlang.ToolchainGoEnv,
			Programs:       []string{"go"},
			VersionPattern: regexp.MustCompile(`^go[0-9]+(\.[0-9]+){0,2}((rc|beta)[0-9]+)?$`),
			ProgramPath:    "bin/go",
			RunSettings:    []string{"GOENV=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOTELEMETRY=off"},
			GoFlags:        []string{"-mod=readonly"},
			Prebuilds:      true,
			SystemPackages: []string{},
			Dependencies:   farmlang.DependenciesGoSum,
		},
		{
			Name:           "dotnet",
			Toolchain:      farmlang.ToolchainDotnetSDK,
			Programs:       []string{"dotnet"},
			VersionPattern: regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$`),
			ProgramPath:    "dotnet",
			RunSettings: []string{
				"DOTNET_CLI_HOME={home}",
				"NUGET_HTTP_CACHE_PATH={temp}/nuget-http",
				"NUGET_PLUGINS_CACHE_PATH={temp}/nuget-plugins",
				"DOTNET_CLI_TELEMETRY_OPTOUT=1",
				"DOTNET_NOLOGO=1",
				"DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1",
				"DOTNET_GENERATE_ASPNET_CERTIFICATE=false",
				"DOTNET_ADD_GLOBAL_TOOLS_TO_PATH=false",
				"DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=true",
				"DOTNET_MULTILEVEL_LOOKUP=0",
				"MSBUILDDISABLENODEREUSE=1",
				"NuGetAudit=false",
			},
			GoFlags:        []string{},
			SystemPackages: []string{"libunwind8", "libicu-dev"},
			Dependencies:   farmlang.DependenciesNuGetLock,
		},
		{
			Name:           "python",
			Toolchain:      farmlang.ToolchainUVPython,
			Programs:       []string{"python3", "uv"},
			VersionPattern: regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+((a|b|rc)[0-9]+)?\+uv[0-9]+\.[0-9]+\.[0-9]+$`),
			ProgramPath:    "bin/python3",
			RunSettings: []string{
				"UV_OFFLINE=1",
				"UV_PYTHON_DOWNLOADS=never",
				"UV_PYTHON={toolchain}",
				"UV_CACHE_DIR={temp}/uv-cache",
			},
			GoFlags:        []string{},
			SystemPackages: []string{},
			Dependencies:   farmlang.DependenciesUVLock,
		},
	}
	table = append(table, NodeFarmLanguage()...)
	return append(table, farmlang.Facts{
		Name:      "rust",
		Toolchain: farmlang.ToolchainRustup,
		Programs:  []string{"rustc", "cargo", "cargo-nextest"},
		VersionPattern: regexp.MustCompile(
			`^[0-9]+\.[0-9]+\.[0-9]+(-(beta(\.[0-9]+)?|nightly)\.[0-9]{4}-[0-9]{2}-[0-9]{2})?\+nextest[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$`),
		ProgramPath:    "bin/rustc",
		RunSettings:    []string{"CARGO_NET_OFFLINE=true"},
		GoFlags:        []string{},
		SystemPackages: []string{"gcc", "libc6-dev"},
		Dependencies:   farmlang.DependenciesCargoLock,
	})
}

// NodeFarmLanguage returns the facts of the TypeScript language alone, whose toolchain is of the node-dist kind.
func NodeFarmLanguage() farmlang.Table {
	return farmlang.Table{{
		Name:           "typescript",
		Toolchain:      farmlang.ToolchainNodeDist,
		Programs:       []string{"node", "npm"},
		VersionPattern: regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`),
		ProgramPath:    "bin/node",
		RunSettings: []string{
			"npm_config_offline=true",
			"npm_config_audit=false",
			"npm_config_fund=false",
			"npm_config_update_notifier=false",
			"npm_config_logs_dir={temp}/npm-logs",
		},
		GoFlags:        []string{},
		SystemPackages: []string{},
		Dependencies:   farmlang.DependenciesNPMLock,
	}}
}
