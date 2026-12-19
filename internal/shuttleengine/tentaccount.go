// tentaccount.go resolves the account a start inside tenter runs on, which fills the policy's account placeholder.
// It also resolves the variables the started program gets inside tenter for its engine and that account,
// and the PATH it gets there, with the git shim directory ahead of it for a session and absent for a code run.

package shuttleengine

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// TentAccount is the account a start inside tenter runs on.
type TentAccount struct {
	// Dir is the account's confined config directory, the value of the policy's account placeholder.
	// It holds a stand-in login in place of the account's real one.
	Dir string
	// LoginFile is the account's real login file, outside Dir, the value of the policy's login placeholder.
	LoginFile string
	// Env holds the variables a program inside tenter gets for the account, by name;
	// an empty value removes its variable.
	Env map[string]string
}

// TentAccountReader is the optional capability of an engine whose sessions run on accounts.
// It tells a start inside tenter the account it runs on and the variables the engine's program gets there.
// Each account it returns is ready for a start: its confined config directory holds a fresh stand-in login.
// Read inside a tent, which reaches no real login, the directory is left as the start of that tent made it.
type TentAccountReader interface {
	// TentEnv returns the variables, by name, that every program of the engine lym starts inside tenter gets.
	TentEnv() map[string]string
	// LaunchedTentAccount returns the account the launch whose record lies in dir ran on.
	// found is false when dir holds no record of an account.
	// It refuses an account that is neither the default one nor registered on this machine, naming the way forward.
	// It also refuses an account whose confined config directory cannot be made ready.
	LaunchedTentAccount(dir string) (account TentAccount, found bool, err error)
	// NextTentAccount returns the account a fresh launch of the told worktree runs on now.
	// It judges what the machine has stored and sends no request, so a launch that reads anew may pick another.
	// It refuses as LaunchedTentAccount does.
	NextTentAccount() (TentAccount, error)
}

// tentAccountReaderOf returns engine's TentAccountReader, nil when engine has none.
func tentAccountReaderOf(engine Engine) TentAccountReader {
	reader, _ := engine.(TentAccountReader)
	return reader
}

// launchedTentAccount returns the resolver of the account the launch recorded in dir ran on, as reader reads it.
// A nil reader names no account, and so does the nil resolver it returns.
// A dir whose record names no account is an error naming the way forward.
func launchedTentAccount(reader TentAccountReader, dir string) func() (TentAccount, error) {
	if reader == nil {
		return nil
	}
	return func() (TentAccount, error) {
		account, found, err := reader.LaunchedTentAccount(dir)
		if err != nil {
			return TentAccount{}, err
		}
		if !found {
			return TentAccount{}, fmt.Errorf("shuttle: the launch recorded in %s names no account; way forward: start the session afresh, so its launch records the account it runs on", dir)
		}
		return account, nil
	}
}

// openedTentAccount returns the account the session opened under anchorPath for the strand strandGUID launched on.
// With no such session, or one whose launch recorded no account, it returns the account a fresh launch takes now.
// An engine that keeps no accounts records none for a session it opens.
func openedTentAccount(reader TentAccountReader, anchorPath, strandGUID string) (TentAccount, error) {
	sessionDir, err := findOpenSession(anchorPath, strandGUID)
	if errors.Is(err, ErrNoRunRecord) {
		return reader.NextTentAccount()
	}
	if err != nil {
		return TentAccount{}, fmt.Errorf("shuttle: find the opened session whose account the start runs on: %w", err)
	}
	account, found, err := reader.LaunchedTentAccount(sessionDir)
	if err != nil {
		return TentAccount{}, err
	}
	if !found {
		return reader.NextTentAccount()
	}
	return account, nil
}

// strandTentAccount returns the account the session of the strand strandGUID runs on, as reader reads it.
// It is the account the shuttle run of that strand launched on, found among the run records under root.
// With no such run it is the account the session opened under anchorPath for that strand launched on.
// A strand shuttle neither ran nor opened runs on the account a fresh launch takes now.
// A lookup that meets an unreadable record is an error, as is a run that names no account.
func strandTentAccount(reader TentAccountReader, root, anchorPath, strandGUID string) (TentAccount, error) {
	_, runDir, err := findRunByStrand(root, strandGUID)
	if errors.Is(err, ErrNoRunRecord) {
		return openedTentAccount(reader, anchorPath, strandGUID)
	}
	if err != nil {
		return TentAccount{}, fmt.Errorf("shuttle: find the run of strand %s, whose account its session runs on: %w", strandGUID, err)
	}
	return launchedTentAccount(reader, runDir)()
}

// revivalTentAccount returns the resolver of the account a revived strand's session runs on, as reader reads it.
// The strand strandGUID runs on the account its shuttle run launched on, found among the run records under root.
// With no such run it is the account the session opened under anchorPath for that strand launched on.
// A strand shuttle neither ran nor opened runs on the account a fresh launch takes now.
// A lookup that meets an unreadable record is an error, as is a run that names no account.
// A nil reader names no account.
func revivalTentAccount(reader TentAccountReader, root, anchorPath, strandGUID string) func() (TentAccount, error) {
	if reader == nil {
		return nil
	}
	return func() (TentAccount, error) {
		return strandTentAccount(reader, root, anchorPath, strandGUID)
	}
}

// codeRunTentAccount returns the resolver of the account the code lym runs runs on, as reader reads it.
// Code started from the session of the strand named strandName runs on the account that strand's session runs on.
// The strand is the one of that name in the reed state under anchorPath,
// so a record that a dead strand of the same name left behind is never read.
// Its session's account is the one its shuttle run launched on, found among the run records under root.
// With no such run it is the one its session opened under anchorPath launched on.
// Code started outside every session, with strandName empty, runs on the account a fresh launch takes now.
// So does code started from a strand reed does not hold, or from one shuttle neither ran nor opened.
// An unreadable reed state or record is an error, as is a run that names no account.
// A nil reader names no account.
func codeRunTentAccount(reader TentAccountReader, root, anchorPath, strandName string) func() (TentAccount, error) {
	if reader == nil {
		return nil
	}
	return func() (TentAccount, error) {
		if strandName == "" {
			return reader.NextTentAccount()
		}
		reedState, err := reedengine.LoadState(filepath.Join(anchorPath, lymdirs.DotLymDirName))
		if err != nil {
			return TentAccount{}, err
		}
		if reedState == nil {
			return reader.NextTentAccount()
		}
		for _, strand := range reedState.Strands {
			if strand.Name == strandName {
				return strandTentAccount(reader, root, anchorPath, strand.GUID)
			}
		}
		return reader.NextTentAccount()
	}
}

// withoutAccountVariables returns the resolver of resolve's account with each of its variables removed from the program.
// The code a session starts inside its tent may not reach the account, so a variable naming it would mislead that code.
// A nil resolve names no account, and so does the nil resolver it returns.
func withoutAccountVariables(resolve func() (TentAccount, error)) func() (TentAccount, error) {
	if resolve == nil {
		return nil
	}
	return func() (TentAccount, error) {
		account, err := resolve()
		if err != nil {
			return TentAccount{}, err
		}
		removed := make(map[string]string, len(account.Env))
		for name := range account.Env {
			removed[name] = ""
		}
		account.Env = removed
		return account, nil
	}
}

// tentPath is how a program inside tenter gets its PATH.
type tentPath struct {
	// Path is the literal PATH of a program with no shim directory, where empty removes the variable.
	// Beside a shim directory it is the literal PATH after that directory, where empty stands for the pane shell's own.
	Path string
	// ShimDir is the git shim directory that goes first on PATH, empty for a program that gets none.
	ShimDir string
}

// sessionPath returns the PATH of a session launched in the tenter at tenterPath:
// the git shim directory, then this process's PATH without any shim directory and with every link resolved.
// It fails when no shim directory can be named for the binary.
func sessionPath(seams tenterSeams, tenterPath string) (tentPath, error) {
	path, err := revivalPath(seams, tenterPath)
	if err != nil {
		return tentPath{}, err
	}
	path.Path = codeRunPath(seams).Path
	return path, nil
}

// revivalPath returns the PATH of a session revived in the tenter at tenterPath:
// the git shim directory, then the pane shell's own PATH.
// A revival thereby takes nothing of the reviving process's PATH.
// It fails when no shim directory can be named for the binary.
func revivalPath(seams tenterSeams, tenterPath string) (tentPath, error) {
	shimDirOf := seams.gitShimDir
	if shimDirOf == nil {
		shimDirOf = tenting.GitShimDir
	}
	shimDir, err := shimDirOf(tenterPath)
	if err != nil {
		return tentPath{}, err
	}
	return tentPath{ShimDir: shimDir}, nil
}

// codeRunPath returns the PATH of code lym runs:
// this process's PATH without any git shim directory, with every link resolved and missing entries dropped.
func codeRunPath(seams tenterSeams) tentPath {
	processPath := os.Getenv("PATH")
	if seams.path != nil {
		processPath = seams.path()
	}
	root, err := tenting.GitShimRoot()
	if err != nil {
		// With no root, a shim directory is still known by its script.
		root = ""
	}
	return tentPath{Path: tenting.ResolvedPath(tenting.StripGitShimDirs(processPath, root))}
}

// tentConfinement returns AgentConfinement's answer under tenterPath for a start from worktreeRoot in cfg's hub.
// The start runs on the account resolve names, nil for none; resolve is called only when the policy declares the account.
// The account's confined config directory and real login file fill the policy's account placeholders.
// The program inside tenter gets the variables AgentConfinement's answer holds.
// To them come those reader's engine gives every start, then those of the account resolved;
// a nil reader adds none of the engine's.
// It also gets the worktree root and, when the worktree's git data resolves, the git common dir it belongs to.
// Its PATH and shim variable are those of path.
// Inside a tent the empty directory it takes for the account's lasts as long as sessionOwner.
// home answers the user's home directory, which holds the hub's agent cache; nil takes the process's own.
func tentConfinement(tenterPath string, cfg Config, worktreeRoot, sessionOwner string, reader TentAccountReader, resolve func() (TentAccount, error), path tentPath, home func() (string, error)) (tenting.Confinement, error) {
	var account TentAccount
	var placeholders func() (tenting.Account, error)
	if resolve != nil {
		placeholders = func() (tenting.Account, error) {
			var err error
			account, err = resolve()
			return tenting.Account{ConfigDir: account.Dir, LoginFile: account.LoginFile}, err
		}
	}
	confinement, err := AgentConfinement(tenterPath, cfg.BoltDir, worktreeRoot, cfg.RecordsDir, sessionOwner, placeholders, home)
	if err != nil {
		return tenting.Confinement{}, err
	}
	env := confinement.Env
	if reader != nil {
		maps.Copy(env, reader.TentEnv())
	}
	maps.Copy(env, account.Env)
	env[tenting.WorktreeEnv] = worktreeRoot
	if path.ShimDir == "" {
		env["PATH"] = path.Path
	} else {
		confinement.OuterPath = path.Path
	}
	confinement.PathPrefix = path.ShimDir
	env[tenting.GitShimDirEnv] = path.ShimDir
	if geometry, err := dotgit.Read(worktreeRoot); err == nil {
		env[tenting.CodeStoreEnv] = filepath.Clean(geometry.CommonDir)
	}
	return confinement, nil
}
