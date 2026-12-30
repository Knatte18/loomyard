// sourcekey.go keys a build of `cmd/lym` by the source and settings it is built from,
// so the store hands back an earlier build of the same source without a `go build`.

package gaterun

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/Knatte18/loomyard/internal/gocmdenv"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// sourceIndexPrefix starts the name of a store entry that names the binary built from one source key.
// The first 16 hex digits of the key follow it.
const sourceIndexPrefix = "source-"

// unstableGoEnv is the `go env` entry the source key leaves out: go renders it from a fresh temp directory at every run.
const unstableGoEnv = "GOGCCFLAGS"

// listedFields are the `go list -json` fields the source key reads.
const listedFields = "ImportPath,Dir,Standard,Module,GoFiles,CgoFiles,CFiles,CXXFiles,MFiles,HFiles,FFiles,SFiles,SwigFiles,SwigCXXFiles,SysoFiles,EmbedFiles"

// listedPackage is one package `go list -deps -json` prints, with the fields the source key reads.
type listedPackage struct {
	ImportPath string
	Dir        string
	Standard   bool
	Module     *struct {
		Path    string
		Version string
		GoMod   string
	}
	GoFiles, CgoFiles, CFiles, CXXFiles, MFiles, HFiles, FFiles, SFiles []string
	SwigFiles, SwigCXXFiles, SysoFiles, EmbedFiles                      []string
}

// BuildStamp renders the VCS identity a build of `lym` carries, its revision and modified flag, as a LymBuild's Stamp.
// An empty revision is an unknown identity and renders empty.
func BuildStamp(revision string, modified bool) string {
	if revision == "" {
		return ""
	}
	return revision + " modified=" + strconv.FormatBool(modified)
}

// lymSourceKey returns the hex SHA-256 that names the build of `<root>/cmd/lym` that build describes.
// The key covers the build's stamp and flags, the `go env` the build sees but for `GOGCCFLAGS`,
// and each package the build compiles outside the standard library:
// its import path, its module's path, version and go.mod, and the name and content of each file it compiles or embeds.
// The `go env` output names the toolchain's version and target, so another toolchain gives another key.
func lymSourceKey(ctx context.Context, build LymBuild) (string, error) {
	sum := sha256.New()
	field := func(value string) {
		sum.Write([]byte(value))
		sum.Write([]byte{0})
	}
	field(build.Stamp)
	if build.Tent != nil {
		// A tent can lack git, and the binary then carries no VCS identity.
		field("in a tent")
	}
	for _, flag := range build.Flags {
		field(flag)
	}
	goEnvJSON, err := goOutput(ctx, build, "env", "-json")
	if err != nil {
		return "", err
	}
	var goEnv map[string]string
	if err := json.Unmarshal(goEnvJSON, &goEnv); err != nil {
		return "", fmt.Errorf("read the go env of lym's build: %w", err)
	}
	delete(goEnv, unstableGoEnv)
	// A map encodes with its keys sorted, so equal environments hash alike.
	stableEnv, err := json.Marshal(goEnv)
	if err != nil {
		return "", err
	}
	sum.Write(stableEnv)
	listing, err := goOutput(ctx, build, slices.Concat([]string{"list", "-deps", "-trimpath"}, build.Flags, []string{"-json=" + listedFields, "./cmd/lym"})...)
	if err != nil {
		return "", err
	}
	modules := map[string]bool{}
	decoder := json.NewDecoder(bytes.NewReader(listing))
	for decoder.More() {
		var pkg listedPackage
		if err := decoder.Decode(&pkg); err != nil {
			return "", fmt.Errorf("read the go list of lym's packages: %w", err)
		}
		if pkg.Standard {
			continue
		}
		field(pkg.ImportPath)
		if pkg.Module != nil {
			field(pkg.Module.Path)
			field(pkg.Module.Version)
			if pkg.Module.GoMod != "" && !modules[pkg.Module.GoMod] {
				modules[pkg.Module.GoMod] = true
				if err := hashFile(sum, pkg.Module.GoMod); err != nil {
					return "", err
				}
			}
		}
		files := slices.Concat(pkg.GoFiles, pkg.CgoFiles, pkg.CFiles, pkg.CXXFiles, pkg.MFiles, pkg.HFiles, pkg.FFiles, pkg.SFiles,
			pkg.SwigFiles, pkg.SwigCXXFiles, pkg.SysoFiles, pkg.EmbedFiles)
		for _, name := range files {
			field(name)
			if err := hashFile(sum, filepath.Join(pkg.Dir, name)); err != nil {
				return "", err
			}
		}
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// hashFile writes the SHA-256 of the content of the file at path to sum.
func hashFile(sum hash.Hash, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	content := sha256.New()
	if _, err := io.Copy(content, file); err != nil {
		return err
	}
	sum.Write(content.Sum(nil))
	return nil
}

// goOutput runs build's go command with args in build's root and environment, at low CPU priority.
// It runs outside a tent, so args must neither build nor run anything.
// It returns the command's stdout.
// The log lines name the subcommand alone, never a path.
func goOutput(ctx context.Context, build LymBuild, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, build.GoBinary, args...)
	cmd.Dir = build.Root
	env := build.environ()
	if build.Tent != nil {
		// A tent's environment names neither a home folder nor a PATH.
		env = slices.Concat(os.Environ(), env)
	}
	cmd.Env = gocmdenv.LocalReadOnly(env)
	cmd.WaitDelay = build.PipeWait
	proc.ConfigureGroupKill(cmd, func(pid int, groupErr error) {
		logger.Info("gate test: killed the process group of a go run keying lym's source", "pid", pid, "error", groupErr)
	})
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	logger.Info("gate test: spawning go to key lym's source", "subcommand", args[0])
	err := RunAtLowPriority(cmd)
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	logger.Info("gate test: go run keying lym's source ended", "subcommand", args[0], "error", err)
	if err != nil {
		return nil, fmt.Errorf("go %s: %w: %s", args[0], err, bytes.TrimSpace(stderr.Bytes()))
	}
	return stdout.Bytes(), nil
}
