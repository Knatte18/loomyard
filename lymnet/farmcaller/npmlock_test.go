// npmlock_test.go covers reading a recorded package-lock.json for a farm:
// the registry tarballs an install takes, the causes that keep a run local, and the fetch of a tarball the farm lacks.

package farmcaller_test

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// The recorded package-lock.json testdata/npmlock/sources.txt names the source of, and facts of its lodash 4.17.21 entry.
const (
	recordedNPMLock      = "testdata/npmlock/vitest-workspace.package-lock.json"
	recordedNPMRegistry  = "https://registry.npmjs.org"
	recordedLodashSource = recordedNPMRegistry + "/lodash/-/lodash-4.17.21.tgz"
	// recordedLodashIntegrity is the integrity of lodash 4.17.21 as the recording spells it.
	recordedLodashIntegrity = "sha512-v2kDEe57lecTulaDIuNTPy3Ry4gLGJ6Z1O3vE1krgXZNrsQ+LFTGHVxVjcXPs17LhbZVGedAJv8XZ1tvj5FvSg=="
)

// worktreeWithNPMLock returns a worktree root whose package-lock.json is the recording, with edit applied.
func worktreeWithNPMLock(t *testing.T, edit func(string) string) string {
	t.Helper()
	data, err := os.ReadFile(recordedNPMLock)
	mustDo(t, err)
	root := t.TempDir()
	mustDo(t, os.WriteFile(filepath.Join(root, "package-lock.json"), []byte(edit(string(data))), 0o644))
	return root
}

// unchanged returns text as it is.
func unchanged(text string) string { return text }

func TestNPMLockTarballs(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		arch string
		// edit rewrites the recorded lock; nil leaves the worktree with no lock.
		edit func(string) string
		// include and exclude are tarballs, as `name@version`, the result must and must not hold.
		include, exclude []string
		// count is how many tarballs the result holds.
		count int
		// wantErr is what the error holds; empty means the read succeeds.
		wantErr string
	}{
		// The workspace's own lodash 3.10.1 lies nested under packages/halve/node_modules.
		// The link node_modules/halve, the workspace packages/halve and every other platform's package are skipped.
		// The -musl packages carry no libc field, so a glibc farm takes them too.
		{"AnX64FarmTakesTheLinuxX64PackagesAndTheWorkspacesNestedDependency", "x64", unchanged,
			[]string{
				"@rolldown/binding-linux-x64-gnu@1.3.4", "@rolldown/binding-linux-x64-musl@1.3.4",
				"lightningcss-linux-x64-gnu@1.33.0", "lightningcss-linux-x64-musl@1.33.0",
				"lodash@3.10.1", "lodash@4.17.21", "vitest@5.1.2",
			},
			[]string{
				"@rolldown/binding-linux-arm64-gnu@1.3.4", "@rolldown/binding-darwin-x64@1.3.4", "@rolldown/binding-win32-x64-msvc@1.3.4",
				"@rolldown/binding-wasm32-wasi@1.3.4", "fsevents@2.3.3", "napi-windows-process-start-time@0.1.0", "halve@1.0.0", "halve@",
			},
			39, ""},
		{"AnArm64FarmTakesTheLinuxArm64Packages", "arm64", unchanged,
			[]string{"@rolldown/binding-linux-arm64-gnu@1.3.4", "lightningcss-linux-arm64-musl@1.33.0"},
			[]string{"@rolldown/binding-linux-x64-gnu@1.3.4", "lightningcss-linux-x64-gnu@1.33.0"},
			39, ""},
		{"AGitSourceKeepsTheRunLocal", "x64",
			func(text string) string {
				return strings.Replace(text, recordedLodashSource, "git+ssh://git@github.com/lodash/lodash.git#2da024c", 1)
			},
			nil, nil, 0, `takes node_modules/lodash from "git+ssh://git@github.com/lodash/lodash.git#2da024c"`},
		{"AnIntegrityWithNoSHA512KeepsTheRunLocal", "x64",
			func(text string) string {
				return strings.Replace(text, recordedLodashIntegrity, "sha1-gl3e7sclmS0ws9tHLSbe9aZNz+E=", 1)
			},
			nil, nil, 0, "names no SHA-512 integrity of node_modules/lodash"},
		{"ALockOfVersion1KeepsTheRunLocal", "x64",
			func(text string) string {
				return strings.Replace(text, `"lockfileVersion": 3`, `"lockfileVersion": 1`, 1)
			},
			nil, nil, 0, "is of lockfileVersion 1"},
		{"NoLockKeepsTheRunLocal", "x64", nil, nil, nil, 0, "holds no readable package-lock.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			if tt.edit != nil {
				root = worktreeWithNPMLock(t, tt.edit)
			}

			got, err := farmcaller.NPMLockTarballs(root, tt.arch)

			if (tt.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("NPMLockTarballs(%s) error = %v; want one holding %q", tt.arch, err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if len(got) != tt.count {
				t.Errorf("NPMLockTarballs(%s) holds %d tarballs; want %d: %q", tt.arch, len(got), tt.count, got)
			}
			for _, tarball := range tt.include {
				if !slices.Contains(got, tarball) {
					t.Errorf("NPMLockTarballs(%s) = %q; want it to hold %s", tt.arch, got, tarball)
				}
			}
			for _, tarball := range tt.exclude {
				if slices.Contains(got, tarball) {
					t.Errorf("NPMLockTarballs(%s) = %q; want no %s", tt.arch, got, tarball)
				}
			}
		})
	}
}

func TestNPMLockArchive(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	served := []byte("the lodash tarball the registry serves")
	tests := []struct {
		name string
		// locked is the content whose SHA-512 the lock names for lodash 4.17.21.
		locked []byte
		// status is the registry's answer for the tarball.
		status int
		// wantErr is what the error holds; empty means the archive holds the tarball.
		wantErr string
	}{
		{"ATarballOfTheLocksDigestTravelsUnderItsContentPath", served, http.StatusOK, ""},
		{"ATarballOfAnotherDigestLeavesNoFile", []byte("the tarball the lock was written from"), http.StatusOK, "has the SHA-512"},
		{"ARegistryThatForbidsTheFetchIsNamedWithTheEntry", served, http.StatusForbidden,
			"refused the tarball of the worktree's package-lock.json entry node_modules/lodash with 403 Forbidden"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/lodash/-/lodash-4.17.21.tgz" {
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write(served)
			}))
			t.Cleanup(server.Close)
			digest := sha512.Sum512(tt.locked)
			root := worktreeWithNPMLock(t, func(text string) string {
				text = strings.ReplaceAll(text, recordedNPMRegistry, server.URL)
				return strings.Replace(text, recordedLodashIntegrity, "sha512-"+base64.StdEncoding.EncodeToString(digest[:]), 1)
			})
			fetchRoot := t.TempDir()
			source := farmcaller.DependencySource{
				Language: "typescript", Languages: netkit.ShippedFarmLanguages(), Dir: root, FetchRoot: fetchRoot, Client: server.Client(),
			}
			dep := farmwire.Dependency{Name: "lodash", Version: farmlang.NPMTarballVersion("4.17.21", hex.EncodeToString(digest[:]))}

			archive, err := source.Archive(context.Background(), []farmwire.Dependency{dep})

			if (tt.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("Archive() error = %v; want one holding %q", err, tt.wantErr)
			}
			if err != nil {
				mustDo(t, filepath.WalkDir(fetchRoot, func(path string, entry fs.DirEntry, walkErr error) error {
					if walkErr == nil && !entry.IsDir() {
						t.Errorf("Archive() left %s in the fetch root; want no file of the refused tarball", path)
					}
					return walkErr
				}))
				return
			}
			name, _ := farmlang.NPMContentFile(dep)
			held, err := os.ReadFile(filepath.Join(fetchRoot, "npm-lock", filepath.FromSlash(name)))
			if err != nil || string(held) != string(served) {
				t.Errorf("the fetch root's %s = %q, %v; want the served tarball", name, held, err)
			}
			if archive.Size() == 0 {
				t.Errorf("Archive().Size() = 0; want the stream of the tarball")
			}
		})
	}
}
