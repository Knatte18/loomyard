// tentaccount.go resolves the account a start inside tenter runs on, which fills the policy's account placeholder.
// It also resolves the variables the started program gets inside tenter for its engine and that account,
// and the PATH it gets there.

package shuttleengine

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/dotgit"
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

// resolvedProcessPath returns this process's PATH with every link resolved and missing entries dropped.
func resolvedProcessPath(seams tenterSeams) string {
	processPath := os.Getenv("PATH")
	if seams.path != nil {
		processPath = seams.path()
	}
	return tenting.ResolvedPath(processPath)
}

// tentConfinement returns AgentConfinement's answer under tenterPath for a start from worktreeRoot in cfg's hub.
// The start runs on the account resolve names, nil for none; resolve is called only when the policy declares the account.
// The account's confined config directory and real login file fill the policy's account placeholders.
// The program inside tenter gets the variables AgentConfinement's answer holds.
// To them come those reader's engine gives every start, then those of the account resolved;
// a nil reader adds none of the engine's.
// It also gets, when the worktree's git data resolves, the git common dir the worktree belongs to.
// Its PATH is path, and an empty path leaves it the PATH of the shell that starts tenter.
// home answers the user's home directory, which holds the hub's agent cache; nil takes the process's own.
func tentConfinement(tenterPath string, cfg Config, worktreeRoot string, reader TentAccountReader, resolve func() (TentAccount, error), path string, home func() (string, error)) (tenting.Confinement, error) {
	var account TentAccount
	var placeholders func() (tenting.Account, error)
	if resolve != nil {
		placeholders = func() (tenting.Account, error) {
			var err error
			account, err = resolve()
			return tenting.Account{ConfigDir: account.Dir, LoginFile: account.LoginFile}, err
		}
	}
	confinement, err := AgentConfinement(tenterPath, cfg.BoltDir, worktreeRoot, cfg.RecordsDir, placeholders, home)
	if err != nil {
		return tenting.Confinement{}, err
	}
	env := confinement.Env
	if reader != nil {
		maps.Copy(env, reader.TentEnv())
	}
	maps.Copy(env, account.Env)
	if path != "" {
		env["PATH"] = path
	}
	if geometry, err := dotgit.Read(worktreeRoot); err == nil {
		env[tenting.CodeStoreEnv] = filepath.Clean(geometry.CommonDir)
	}
	return confinement, nil
}
