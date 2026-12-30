// cargolock_test.go covers reading a Cargo.lock for a farm:
// the crates.io crates a run needs, the causes that keep a run local, and the fetch and unpack of a crate the farm lacks.

package farmcaller_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

const (
	gitCratesIndex    = "registry+https://github.com/rust-lang/crates.io-index"
	sparseCratesIndex = "sparse+https://index.crates.io/"
)

// lockChecksum is a SHA-256 in lower-case hex, as a Cargo.lock spells a crate's checksum.
var lockChecksum = strings.Repeat("ab", 32)

// lockPackage returns the text of one [[package]] table of a Cargo.lock; an empty source or checksum is left out.
func lockPackage(name, version, source, checksum string) string {
	text := "[[package]]\nname = \"" + name + "\"\nversion = \"" + version + "\"\n"
	if source != "" {
		text += "source = \"" + source + "\"\n"
	}
	if checksum != "" {
		text += "checksum = \"" + checksum + "\"\n"
	}
	return text + "\n"
}

// worktreeWithCargoLock returns a worktree root whose Cargo.lock holds text.
func worktreeWithCargoLock(t *testing.T, text string) string {
	t.Helper()
	root := t.TempDir()
	mustDo(t, os.WriteFile(filepath.Join(root, "Cargo.lock"), []byte(text), 0o644))
	return root
}

func TestCargoLockDependencies(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	rust := farmwire.Language("rust")
	lock := "version = 4\n\n" +
		lockPackage("app", "0.1.0", "", "") +
		lockPackage("serde", "1.0.0", gitCratesIndex, lockChecksum) +
		lockPackage("serde", "0.9.0", sparseCratesIndex, lockChecksum) +
		lockPackage("anyhow", "1.0.0", sparseCratesIndex, lockChecksum) +
		lockPackage("serde", "1.0.0", sparseCratesIndex, lockChecksum)
	want := []farmwire.Dependency{{Name: "anyhow", Version: "1.0.0"}, {Name: "serde", Version: "0.9.0"}, {Name: "serde", Version: "1.0.0"}}

	root := worktreeWithCargoLock(t, lock)
	got, err := farmcaller.WorktreeDependencies(netkit.ShippedFarmLanguages(), rust, root, nil, nil, nil)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("WorktreeDependencies() = %+v, %v; want %+v", got, err, want)
	}
	if cause := farmcaller.LocalCause(netkit.ShippedFarmLanguages(), rust, root, nil, nil); cause != "" {
		t.Errorf("LocalCause() = %q; want none", cause)
	}
}

func TestCargoLockLocalCause(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	rust := farmwire.Language("rust")
	tests := []struct {
		name string
		// lock is the Cargo.lock text; nil leaves the worktree with no lock.
		lock *string
		// want is the cause, or a text it holds when contains is set.
		want     string
		contains bool
	}{
		{"NoLockKeepsTheRunLocal", nil, "holds no readable Cargo.lock", true},
		{"ALockThatDoesNotParseKeepsTheRunLocal", ptr("[[package\n"), "the worktree's Cargo.lock does not parse", true},
		{"AGitSourceKeepsTheRunLocal",
			ptr(lockPackage("y", "1.0.0", "git+https://github.com/x/y?rev=abc#abc", "")),
			"the worktree's Cargo.lock takes y 1.0.0 from git+https://github.com/x/y?rev=abc#abc, " +
				"which is no crates.io crate a farm can be sent", false},
		{"AnotherRegistryKeepsTheRunLocal",
			ptr(lockPackage("y", "1.0.0", "registry+https://example.com/index", lockChecksum)),
			"the worktree's Cargo.lock takes y 1.0.0 from registry+https://example.com/index, " +
				"which is no crates.io crate a farm can be sent", false},
		{"ACratesIOPackageWithNoChecksumKeepsTheRunLocal",
			ptr(lockPackage("y", "1.0.0", sparseCratesIndex, "")),
			"the worktree's Cargo.lock names no SHA-256 checksum of y 1.0.0; " +
				"way forward: let cargo rewrite the lock, as `cargo update --workspace` does", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			if tt.lock != nil {
				root = worktreeWithCargoLock(t, *tt.lock)
			}

			cause := farmcaller.LocalCause(netkit.ShippedFarmLanguages(), rust, root, nil, nil)
			_, err := farmcaller.WorktreeDependencies(netkit.ShippedFarmLanguages(), rust, root, nil, nil, nil)

			if tt.contains && !strings.Contains(cause, tt.want) || !tt.contains && cause != tt.want {
				t.Errorf("LocalCause() = %q; want %q", cause, tt.want)
			}
			if err == nil || err.Error() != cause {
				t.Errorf("WorktreeDependencies() error = %v; want the cause %q", err, cause)
			}
		})
	}
}

// ptr returns a pointer to text.
func ptr(text string) *string { return &text }

// crateFile is one file of a crate archive, or of the tar stream a farm is sent.
type crateFile struct {
	name    string
	mode    int64
	content string
}

// buildCrate returns a .crate archive, a gzipped tar, that holds files.
func buildCrate(t *testing.T, files []crateFile) []byte {
	t.Helper()
	var packed bytes.Buffer
	zipper := gzip.NewWriter(&packed)
	writer := tar.NewWriter(zipper)
	for _, file := range files {
		mustDo(t, writer.WriteHeader(&tar.Header{Name: file.name, Typeflag: tar.TypeReg, Mode: file.mode, Size: int64(len(file.content))}))
		_, err := writer.Write([]byte(file.content))
		mustDo(t, err)
	}
	mustDo(t, writer.Close())
	mustDo(t, zipper.Close())
	return packed.Bytes()
}

// linkedCrate returns an archive of serde 1.0.0 whose one entry is a link of the tar type linkType.
func linkedCrate(t *testing.T, linkType byte) []byte {
	t.Helper()
	var packed bytes.Buffer
	zipper := gzip.NewWriter(&packed)
	writer := tar.NewWriter(zipper)
	mustDo(t, writer.WriteHeader(&tar.Header{Name: "serde-1.0.0/link", Typeflag: linkType, Linkname: "serde-1.0.0/Cargo.toml", Mode: 0o644}))
	mustDo(t, writer.Close())
	mustDo(t, zipper.Close())
	return packed.Bytes()
}

// serdeCrate returns a well-formed archive of serde 1.0.0, with a stray checksum file of its own at its top.
// It holds src/lib.rs twice, the first copy the longer one.
func serdeCrate(t *testing.T) []byte {
	t.Helper()
	return buildCrate(t, []crateFile{
		{"serde-1.0.0/src/lib.rs", 0o644, "pub fn replaced_by_the_later_copy() {}"},
		{"serde-1.0.0/Cargo.toml", 0o644, "[package]"},
		{"serde-1.0.0/src/lib.rs", 0o644, "pub fn a() {}"},
		{"serde-1.0.0/build.sh", 0o755, "#!/bin/sh"},
		{"serde-1.0.0/.cargo-checksum.json", 0o644, "stray"},
	})
}

// sha256Hex returns the SHA-256 of data in lower-case hex.
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// redirectTransport sends every request to the server at target, whatever host the request names.
type redirectTransport struct{ target *url.URL }

// RoundTrip implements http.RoundTripper.
func (r redirectTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	redirected := request.Clone(request.Context())
	redirected.URL.Scheme, redirected.URL.Host = r.target.Scheme, r.target.Host
	return http.DefaultTransport.RoundTrip(redirected)
}

// serveCrate starts a stand-in for crates.io's download endpoint that serves archive as serde 1.0.0 alone.
// It returns the server and a client whose every request reaches it.
func serveCrate(t *testing.T, archive []byte) (*httptest.Server, *http.Client) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/crates/serde/serde-1.0.0.crate" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(archive)
	}))
	t.Cleanup(server.Close)
	target, err := url.Parse(server.URL)
	mustDo(t, err)
	return server, &http.Client{Transport: redirectTransport{target}}
}

// streamFiles returns the files of the tar stream written by archive, in order, and the stream's length in bytes.
func streamFiles(t *testing.T, archive *farmcaller.DependencyArchive) ([]crateFile, int) {
	t.Helper()
	var stream bytes.Buffer
	mustDo(t, archive.Write(&stream))
	length := stream.Len()
	reader := tar.NewReader(&stream)
	var files []crateFile
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return files, length
		}
		mustDo(t, err)
		content, err := io.ReadAll(reader)
		mustDo(t, err)
		files = append(files, crateFile{header.Name, header.Mode, string(content)})
	}
}

// serdeSource returns the source that archives crates for a run in a folder of a worktree.
// The folder's lock names serde 1.0.0 with checksum, and the worktree's root holds no lock.
func serdeSource(t *testing.T, checksum, fetchRoot string, client *http.Client) farmcaller.DependencySource {
	t.Helper()
	folder := worktreeWithCargoLock(t, "version = 4\n\n"+lockPackage("serde", "1.0.0", sparseCratesIndex, checksum))
	return farmcaller.DependencySource{
		Language: "rust", Languages: netkit.ShippedFarmLanguages(), Dir: filepath.Dir(folder), Commands: []farmcaller.RunCommand{{Dir: folder}},
		FetchRoot: fetchRoot, Client: client,
	}
}

var serdeDependency = farmwire.Dependency{Name: "serde", Version: "1.0.0"}

func TestCargoLockArchiveSendsTheUnpackedCrateAndReusesIt(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	crate := serdeCrate(t)
	checksum := sha256Hex(crate)
	server, client := serveCrate(t, crate)
	fetchRoot := t.TempDir()
	source := serdeSource(t, checksum, fetchRoot, client)
	want := []crateFile{
		{"serde-1.0.0/Cargo.toml", 0o644, "[package]"},
		{"serde-1.0.0/build.sh", 0o755, "#!/bin/sh"},
		{"serde-1.0.0/src/lib.rs", 0o644, "pub fn a() {}"},
		{"serde-1.0.0/.cargo-checksum.json", 0o644, `{"files":{},"package":"` + checksum + `"}`},
	}

	archive, err := source.Archive(context.Background(), []farmwire.Dependency{serdeDependency})

	mustDo(t, err)
	got, length := streamFiles(t, archive)
	if !slices.Equal(got, want) {
		t.Errorf("Archive() stream = %+v; want %+v", got, want)
	}
	if archive.Size() != int64(length) {
		t.Errorf("Archive().Size() = %d; want the stream's length %d", archive.Size(), length)
	}

	server.Close()
	again, err := source.Archive(context.Background(), []farmwire.Dependency{serdeDependency})

	mustDo(t, err)
	if reused, _ := streamFiles(t, again); !slices.Equal(reused, want) {
		t.Errorf("Archive() with the server closed = %+v; want the unpacked crate's stream %+v", reused, want)
	}
}

func TestCargoLockArchiveRefusals(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	evil := buildCrate(t, []crateFile{{"serde-1.0.0/Cargo.toml", 0o644, "[package]"}, {"evil/x", 0o644, "x"}})
	tests := []struct {
		name string
		// served is the archive the stand-in serves.
		served []byte
		// locked is the checksum the lock names; empty means the SHA-256 of served.
		locked  string
		missing farmwire.Dependency
		wantErr string
	}{
		{"AnArchiveOfAnotherChecksumIsRefused", serdeCrate(t), strings.Repeat("cd", 32), serdeDependency, "has the SHA-256"},
		{"AnEntryOutsideTheCratesDirectoryIsRefused", evil, "", serdeDependency, `the entry "evil/x" lies outside the crate's directory serde-1.0.0`},
		{"ASymbolicLinkEntryIsRefused", linkedCrate(t, tar.TypeSymlink), "", serdeDependency, `the entry "serde-1.0.0/link" is no directory or regular file`},
		{"AHardLinkEntryIsRefused", linkedCrate(t, tar.TypeLink), "", serdeDependency, `the entry "serde-1.0.0/link" is no directory or regular file`},
		{"ACrateTheLockDoesNotNameIsRefused", serdeCrate(t), "", farmwire.Dependency{Name: "tokio", Version: "1.0.0"}, "names no crates.io crate tokio 1.0.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, client := serveCrate(t, tt.served)
			fetchRoot := t.TempDir()
			checksum := tt.locked
			if checksum == "" {
				checksum = sha256Hex(tt.served)
			}
			source := serdeSource(t, checksum, fetchRoot, client)

			_, err := source.Archive(context.Background(), []farmwire.Dependency{tt.missing})

			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Archive() error = %v; want one holding %q", err, tt.wantErr)
			}
			unpacked := filepath.Join(fetchRoot, "cargo-lock", "crates", "serde-1.0.0")
			if _, err := os.Stat(unpacked); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("Archive() left %s, err %v; want no unpacked crate", unpacked, err)
			}
		})
	}
}
