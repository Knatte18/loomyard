// tentaccount.go resolves the account a start inside tenter runs on, which fills the policy's account placeholder.
// It also resolves the variables the started program gets inside tenter for its engine and that account.

package shuttleengine

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// TentAccount is the account a start inside tenter runs on.
type TentAccount struct {
	// Dir is the account's config directory, the value of the policy's account placeholder.
	Dir string
	// Env holds the variables a program inside tenter gets for the account, by name;
	// an empty value removes its variable.
	Env map[string]string
}

// TentAccountReader is the optional capability of an engine whose sessions run on accounts.
// It tells a start inside tenter the account it runs on and the variables the engine's program gets there.
type TentAccountReader interface {
	// TentEnv returns the variables, by name, that every program of the engine lym starts inside tenter gets.
	TentEnv() map[string]string
	// LaunchedTentAccount returns the account the launch whose record lies in dir ran on.
	// found is false when dir holds no record of an account.
	// It refuses an account that is neither the default one nor registered on this machine, naming the way forward.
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

// tentConfinement returns AgentConfinement's answer under tenterPath for a start from worktreeRoot in cfg's hub.
// The start runs on the account resolve names, nil for none; resolve is called only when the policy declares the account.
// The program inside tenter gets the variables reader's engine gives every start, then those of the account resolved;
// a nil reader adds none of the engine's.
// It also gets the worktree root and, when the worktree's git data resolves, the git common dir it belongs to.
// Its temp directory lasts as long as sessionOwner.
func tentConfinement(tenterPath string, cfg Config, worktreeRoot, sessionOwner string, reader TentAccountReader, resolve func() (TentAccount, error)) (tenting.Confinement, error) {
	var account TentAccount
	var accountDir func() (string, error)
	if resolve != nil {
		accountDir = func() (string, error) {
			var err error
			account, err = resolve()
			return account.Dir, err
		}
	}
	confinement, err := AgentConfinement(tenterPath, cfg.BoltDir, worktreeRoot, cfg.RecordsDir, sessionOwner, accountDir)
	if err != nil {
		return tenting.Confinement{}, err
	}
	env := map[string]string{}
	if reader != nil {
		maps.Copy(env, reader.TentEnv())
	}
	maps.Copy(env, account.Env)
	env[tenting.WorktreeEnv] = worktreeRoot
	if geometry, err := dotgit.Read(worktreeRoot); err == nil {
		env[tenting.CodeStoreEnv] = filepath.Clean(geometry.CommonDir)
	}
	confinement.Env = env
	return confinement, nil
}
