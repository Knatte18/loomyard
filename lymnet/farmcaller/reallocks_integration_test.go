// reallocks_integration_test.go reads the locks that real npm, uv and cargo write for small projects:
// which packages a farm is sent, and which sources keep a run on this machine.
// Go and .NET projects stand beside them, whose sources the project files name themselves.

package farmcaller_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// wheelOf returns a pure Python wheel of the package name at version that needs nothing.
func wheelOf(t *testing.T, name, version string) []byte {
	t.Helper()
	var packed bytes.Buffer
	writer := zip.NewWriter(&packed)
	info := name + "-" + version + ".dist-info/"
	for _, file := range []struct{ name, content string }{
		{name + ".py", "VERSION = '" + version + "'\n"},
		{info + "METADATA", "Metadata-Version: 2.1\nName: " + name + "\nVersion: " + version + "\n"},
		{info + "WHEEL", "Wheel-Version: 1.0\nGenerator: test\nRoot-Is-Purelib: true\nTag: py3-none-any\n"},
		{info + "RECORD", ""},
	} {
		entry, err := writer.Create(file.name)
		mustDo(t, err)
		_, err = entry.Write([]byte(file.content))
		mustDo(t, err)
	}
	mustDo(t, writer.Close())
	return packed.Bytes()
}

// servePackages starts a registry that serves the npm packages plain and outer 1.0.0, of which outer bundles inner.
// It also serves the Python packages alpha 1.0, beta 1.0 and beta 2.0.
func servePackages(t *testing.T) *httptest.Server {
	t.Helper()
	files := map[string][]byte{}
	mux := http.NewServeMux()
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)

	inner := `{"name":"inner","version":"1.0.0"}`
	for name, tarball := range map[string][]crateFile{
		"plain": {{"package/package.json", 0o644, `{"name":"plain","version":"1.0.0"}`}},
		"outer": {
			{"package/package.json", 0o644, `{"name":"outer","version":"1.0.0","dependencies":{"inner":"1.0.0"},"bundleDependencies":["inner"]}`},
			{"package/node_modules/inner/package.json", 0o644, inner},
		},
	} {
		packed := buildCrate(t, tarball)
		digest := sha512.Sum512(packed)
		var manifest map[string]any
		mustDo(t, json.Unmarshal([]byte(tarball[0].content), &manifest))
		file := "/" + name + "/-/" + name + "-1.0.0.tgz"
		manifest["dist"] = map[string]any{
			"tarball": server.URL + file, "integrity": "sha512-" + base64.StdEncoding.EncodeToString(digest[:]),
		}
		listing, err := json.Marshal(map[string]any{
			"name": name, "dist-tags": map[string]any{"latest": "1.0.0"}, "versions": map[string]any{"1.0.0": manifest},
		})
		mustDo(t, err)
		files[file], files["/"+name] = packed, listing
	}
	for name, versions := range map[string][]string{"alpha": {"1.0"}, "beta": {"1.0", "2.0"}} {
		var links strings.Builder
		for _, version := range versions {
			wheel := name + "-" + version + "-py3-none-any.whl"
			packed := wheelOf(t, name, version)
			files["/wheels/"+wheel] = packed
			links.WriteString(`<a href="/wheels/` + wheel + `#sha256=` + sha256Hex(packed) + `">` + wheel + "</a>\n")
		}
		files["/simple/"+name+"/"] = []byte("<!DOCTYPE html><html><body>" + links.String() + "</body></html>")
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		content, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/simple/") {
			w.Header().Set("Content-Type", "text/html")
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(content))
	})
	return server
}

//lym:watch lymnet/farmcaller/*.go lymnet/farmlang/*.go lymnet/farmwire/*.go lymnet/testkit/netkit/*.go
func TestTheSourcesOfARealProjectAreSentOrKeepTheRunHere(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	server := servePackages(t)
	npmLock := []string{"npm", "install", "--package-lock-only", "--ignore-scripts", "--no-audit", "--no-fund"}
	uvLock := []string{"uv", "lock"}
	cargoLock := []string{"cargo", "generate-lockfile", "--offline"}
	pythonProject := func(name, rest string) string {
		return "[project]\nname = \"" + name + "\"\nversion = \"0.1.0\"\nrequires-python = \">=3.11\"\n" + rest
	}
	crate := func(name, rest string) string {
		return "[package]\nname = \"" + name + "\"\nversion = \"0.1.0\"\nedition = \"2021\"\n" + rest
	}
	index := "\n[[tool.uv.index]]\nurl = \"" + server.URL + "/simple\"\ndefault = true\n"
	tests := []struct {
		name     string
		language farmwire.Language
		// lock is the command that writes the project's lock; nil for a language whose project files name the sources.
		lock []string
		// files are keyed by slash path; the worktree is tree, and shared a folder beside it.
		files map[string]string
		// want are the dependencies sent, as `name@version`; nil leaves them unread.
		want []string
		// wantCause is what the cause that keeps the run here holds; empty means the run may go.
		wantCause string
		// notCause is what the cause must not hold.
		notCause string
		// folder is the slash path in the worktree the lock command and the run's one command run in.
		// Empty runs the lock command at the root and names no command.
		folder string
	}{
		// In the next three the folder keeps a lock from before it joined the workspace.
		{name: "NPMAMemberWithAnOldLock", language: "typescript", lock: npmLock, folder: "packages/a", files: map[string]string{
			"tree/package.json":                 `{"name":"app","version":"1.0.0","workspaces":["packages/*"]}`,
			"tree/packages/a/package.json":      `{"name":"a","version":"1.0.0","dependencies":{"plain":"1.0.0"}}`,
			"tree/packages/a/package-lock.json": npmLockNaming("lodash"),
		}, want: []string{"plain@1.0.0"}},
		{name: "UVAMemberWithAnOldLock", language: "python", lock: uvLock, folder: "packages/a", files: map[string]string{
			"tree/pyproject.toml":            "[tool.uv.workspace]\nmembers = [\"packages/*\"]\n" + index,
			"tree/packages/a/pyproject.toml": pythonProject("a", "dependencies = [\"alpha\"]\n"),
			"tree/packages/a/uv.lock":        uvLockNaming("idna"),
		}, want: []string{"alpha@1.0"}},
		{name: "CargoAMemberWithAnOldLock", language: "rust", lock: cargoLock, folder: "crates/a", files: map[string]string{
			"tree/Cargo.toml":          "[workspace]\nresolver = \"2\"\nmembers = [\"crates/*\"]\n",
			"tree/crates/a/Cargo.toml": crate("a", ""),
			"tree/crates/a/src/lib.rs": "",
			"tree/crates/a/Cargo.lock": lockPackage("serde", "1.0.0", sparseCratesIndex, lockChecksum),
		}, want: []string{}},
		{name: "NPMALinkOutside", language: "typescript", lock: npmLock, files: map[string]string{
			"tree/package.json":   `{"name":"app","version":"1.0.0","dependencies":{"shared":"file:../shared"}}`,
			"shared/package.json": `{"name":"shared","version":"1.0.0"}`,
		}, wantCause: `package-lock.json takes node_modules/shared from "../shared"`},
		{name: "NPMALinkInside", language: "typescript", lock: npmLock, files: map[string]string{
			"tree/package.json":        `{"name":"app","version":"1.0.0","dependencies":{"shared":"file:shared"}}`,
			"tree/shared/package.json": `{"name":"shared","version":"1.0.0"}`,
		}, want: []string{}},
		{name: "NPMTheRootsOwnBundleIsSentAndAPackagesIsNot", language: "typescript", lock: npmLock, files: map[string]string{
			"tree/package.json": `{"name":"app","version":"1.0.0","dependencies":{"outer":"1.0.0","plain":"1.0.0"},"bundleDependencies":["plain"]}`,
		}, want: []string{"outer@1.0.0", "plain@1.0.0"}},
		{name: "NPMAPackagesBundleInsideTheRootsBundleIsNotSent", language: "typescript", lock: npmLock, files: map[string]string{
			"tree/package.json": `{"name":"app","version":"1.0.0","dependencies":{"outer":"1.0.0","plain":"1.0.0"},"bundleDependencies":["outer","plain"]}`,
		}, want: []string{"outer@1.0.0", "plain@1.0.0"}},
		{name: "UVADirectoryOutside", language: "python", lock: uvLock, files: map[string]string{
			"tree/pyproject.toml":   pythonProject("app", "dependencies = [\"shared\"]\n\n[tool.uv.sources]\nshared = { path = \"../shared\" }\n"),
			"shared/pyproject.toml": pythonProject("shared", ""),
		}, wantCause: `uv.lock takes shared from "../shared"`},
		{name: "UVADirectoryInside", language: "python", lock: uvLock, files: map[string]string{
			"tree/pyproject.toml":        pythonProject("app", "dependencies = [\"shared\"]\n\n[tool.uv.sources]\nshared = { path = \"shared\" }\n"),
			"tree/shared/pyproject.toml": pythonProject("shared", ""),
		}, want: []string{}},
		{name: "UVTheGroupsOfAWorkspaceRootThatIsNoProjectAreSent", language: "python", lock: uvLock, files: map[string]string{
			"tree/pyproject.toml": "[tool.uv.workspace]\nmembers = [\"packages/a\"]\n\n[dependency-groups]\n" +
				"dev = [\"beta==1.0 ; python_version < '3.12'\", \"beta==2.0 ; python_version >= '3.12'\"]\n" + index,
			"tree/packages/a/pyproject.toml": pythonProject("a", "dependencies = [\"alpha\"]\n"),
		}, want: []string{"alpha@1.0", "beta@2.0"}},
		{name: "UVAFolderOfWheelsIsNamedAsOne", language: "python", lock: uvLock, files: map[string]string{
			"tree/pyproject.toml":                         pythonProject("app", "dependencies = [\"vendored\"]\n\n[tool.uv]\nno-index = true\nfind-links = [\"vendor\"]\n"),
			"tree/vendor/vendored-1.0.0-py3-none-any.whl": string(wheelOf(t, "vendored", "1.0.0")),
		}, wantCause: "takes vendored 1.0.0 from the local folder vendor", notCause: "with no wheel"},
		{name: "CargoAPathOutsideThatAMemberInherits", language: "rust", lock: cargoLock, files: map[string]string{
			"tree/Cargo.toml":            "[workspace]\nresolver = \"2\"\nmembers = [\"crates/*\"]\n\n[workspace.dependencies]\nshared = { path = \"../shared\" }\n",
			"tree/crates/app/Cargo.toml": crate("app", "\n[dependencies]\nshared.workspace = true\n"),
			"tree/crates/app/src/lib.rs": "",
			"shared/Cargo.toml":          crate("shared", ""),
			"shared/src/lib.rs":          "",
		}, wantCause: `Cargo.toml takes shared from "../shared"`},
		{name: "CargoAPathOutsideThatAPathDependencyTakes", language: "rust", lock: cargoLock, files: map[string]string{
			"tree/Cargo.toml":      crate("app", "\n[target.'cfg(unix)'.dev-dependencies]\nnear = { path = \"near\" }\n"),
			"tree/src/lib.rs":      "",
			"tree/near/Cargo.toml": crate("near", "\n[dependencies]\nother = { path = \"../../shared\", package = \"shared\" }\n"),
			"tree/near/src/lib.rs": "",
			"shared/Cargo.toml":    crate("shared", ""),
			"shared/src/lib.rs":    "",
		}, wantCause: `near/Cargo.toml takes shared from "../../shared"`},
		{name: "CargoAPatchOutside", language: "rust", lock: cargoLock, files: map[string]string{
			"tree/Cargo.toml":   crate("app", "\n[dependencies]\nshared = \"0.1\"\n\n[patch.crates-io]\nshared = { path = \"../shared\" }\n"),
			"tree/src/lib.rs":   "",
			"shared/Cargo.toml": crate("shared", ""),
			"shared/src/lib.rs": "",
		}, wantCause: `Cargo.toml takes shared from "../shared"`},
		{name: "CargoPathsInsideAndAnUnusedOneOutside", language: "rust", lock: cargoLock, files: map[string]string{
			"tree/Cargo.toml": "[workspace]\nresolver = \"2\"\nmembers = [\"crates/*\"]\n\n[workspace.dependencies]\n" +
				"near = { path = \"near\" }\nshared = { path = \"../shared\" }\n",
			"tree/crates/app/Cargo.toml": crate("app", "\n[dependencies]\nnear.workspace = true\n"),
			"tree/crates/app/src/lib.rs": "",
			"tree/near/Cargo.toml":       crate("near", ""),
			"tree/near/src/lib.rs":       "",
			"tree/crates/README.md":      "",
		}, want: []string{}},
		{name: "CargoAPathOutsideThatAnotherWorkspaceInTheTreeHandsDown", language: "rust", lock: cargoLock, files: map[string]string{
			"tree/Cargo.toml":            crate("app", "\n[dependencies]\nnear = { path = \"other/near\" }\n"),
			"tree/src/lib.rs":            "",
			"tree/other/Cargo.toml":      "[workspace]\nresolver = \"2\"\nmembers = [\"near\"]\n\n[workspace.dependencies]\nshared = { path = \"../../shared\" }\n",
			"tree/other/near/Cargo.toml": crate("near", "\n[dependencies]\nshared.workspace = true\n"),
			"tree/other/near/src/lib.rs": "",
			"shared/Cargo.toml":          crate("shared", ""),
			"shared/src/lib.rs":          "",
		}, wantCause: `other/Cargo.toml takes shared from "../../shared"`},
		{name: "GoAReplaceOutside", language: "go", files: map[string]string{
			"tree/go.mod": "module example.com/app\n\ngo 1.26\n\nrequire example.com/shared v0.0.0\n\nreplace example.com/shared => ../shared\n",
		}, wantCause: `go.mod takes example.com/shared from "../shared"`},
		{name: "GoAReplaceOutsideInAModuleAWorkspaceUses", language: "go", files: map[string]string{
			"tree/go.work":    "go 1.26\n\nuse ./app\n",
			"tree/app/go.mod": "module example.com/app\n\ngo 1.26\n\nreplace example.com/shared => ../../shared\n",
		}, wantCause: `app/go.mod takes example.com/shared from "../../shared"`},
		{name: "GoAWorkspaceThatUsesAModuleOutside", language: "go", files: map[string]string{
			"tree/go.work": "go 1.26\n\nuse (\n\t.\n\t../shared\n)\n",
			"tree/go.mod":  "module example.com/app\n\ngo 1.26\n",
		}, wantCause: `go.work takes a module from "../shared"`},
		{name: "GoAReplaceInside", language: "go", files: map[string]string{
			"tree/go.mod":        "module example.com/app\n\ngo 1.26\n\nreplace example.com/shared => ./shared\n",
			"tree/shared/go.mod": "module example.com/shared\n\ngo 1.26\n",
		}, want: []string{}},
		{name: "DotnetAReferenceOutside", language: "dotnet", files: map[string]string{
			"tree/src/App.csproj": `<Project><ItemGroup><ProjectReference Include="..\..\shared\Shared.csproj" />` +
				`<ProjectReference Include="$(LibDir)Lib.csproj" /></ItemGroup></Project>`,
			"shared/Shared.csproj": "<Project />",
		}, wantCause: "builds the project ../shared/Shared.csproj, which lies outside the worktree"},
		{name: "DotnetAReferenceInside", language: "dotnet", files: map[string]string{
			"tree/src/App.csproj":       `<Project><ItemGroup><ProjectReference Include="..\shared\Shared.csproj" /></ItemGroup></Project>`,
			"tree/shared/Shared.csproj": "<Project />",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			work := t.TempDir()
			root := filepath.Join(work, "tree")
			for name, content := range tt.files {
				file := filepath.Join(work, filepath.FromSlash(name))
				mustDo(t, os.MkdirAll(filepath.Dir(file), 0o755))
				mustDo(t, os.WriteFile(file, []byte(content), 0o644))
			}
			if tt.lock != nil {
				if _, err := exec.LookPath(tt.lock[0]); err != nil {
					t.Skip(tt.lock[0] + " is not on PATH")
				}
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				cmd := exec.CommandContext(ctx, tt.lock[0], tt.lock[1:]...)
				cmd.Dir = filepath.Join(root, filepath.FromSlash(tt.folder))
				cmd.Env = append(os.Environ(),
					"npm_config_registry="+server.URL, "npm_config_strict_ssl=false", "npm_config_cache="+filepath.Join(work, "npm-cache"),
					"npm_config_userconfig="+filepath.Join(work, "npmrc"),
					"npm_config_offline=false", "XDG_CONFIG_HOME="+filepath.Join(work, "config"),
					"UV_CACHE_DIR="+filepath.Join(work, "uv-cache"), "UV_INSECURE_HOST="+strings.TrimPrefix(server.URL, "https://"),
					"UV_PYTHON_DOWNLOADS=never")
				// A farm's run sets both, and the project's own index is to be read here.
				cmd.Env = slices.DeleteFunc(cmd.Env, func(entry string) bool {
					return strings.HasPrefix(entry, "UV_OFFLINE=") || strings.HasPrefix(entry, "UV_FIND_LINKS=")
				})
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s: %v\n%s", strings.Join(tt.lock, " "), err, output)
				}
			}
			toolchain := func() (farmwire.Toolchain, error) {
				return farmwire.Toolchain{Language: tt.language, Version: "3.12.7+uv0.13.9"}, nil
			}

			var commands []farmcaller.RunCommand
			if tt.folder != "" {
				commands = []farmcaller.RunCommand{{Dir: filepath.Join(root, filepath.FromSlash(tt.folder))}}
			}

			cause := farmcaller.LocalCause(netkit.ShippedFarmLanguages(), tt.language, root, commands, toolchain)

			if (cause == "") != (tt.wantCause == "") || !strings.Contains(cause, tt.wantCause) ||
				tt.notCause != "" && strings.Contains(cause, tt.notCause) {
				t.Fatalf("LocalCause() = %q; want a cause holding %q and not %q", cause, tt.wantCause, tt.notCause)
			}
			if tt.want == nil {
				return
			}
			dependencies, err := farmcaller.WorktreeDependencies(netkit.ShippedFarmLanguages(), tt.language, root, commands, toolchain, nil)
			mustDo(t, err)
			got := []string{}
			for _, dependency := range dependencies {
				version, _, _ := strings.Cut(dependency.Version, "/")
				got = append(got, dependency.Name+"@"+version)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("WorktreeDependencies() = %q; want %q", got, tt.want)
			}
		})
	}
}
