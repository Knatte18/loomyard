// tentconfig.go makes the config directory a Claude session inside tenter runs on, apart from its account's real login.
// Each account has one such confined config directory under the per-user lym state directory.
// It holds a stand-in login, the account's Claude Code state and links to the entries every account shares,
// so the session runs as on the account while the real login stays where no grant reaches it.

package claudeengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// standInToken is the access and refresh token of a stand-in login, which no provider accepts.
const standInToken = "stand-in"

// standInLifetime is how far ahead of its writing a stand-in login expires, so Claude Code never refreshes it.
const standInLifetime = 365 * 24 * time.Hour

// claudeStateFileName is Claude Code's state file: its first-run marks, its trust marks and its MCP servers.
// It lies in the config directory CLAUDE_CONFIG_DIR names, and in the home directory for the default one.
const claudeStateFileName = ".claude.json"

// oauthKey is the member of a Claude login file that holds the OAuth login.
const oauthKey = "claudeAiOauth"

// rmGuardDirName is the directory of the config directory that Claude Code writes its wrapper for rm into.
// The session's shells run that wrapper in place of rm.
const rmGuardDirName = "rm-guard"

// tentConfigDir returns the confined config directory of the account named account, a number or the default's name.
func (c *Claude) tentConfigDir(account string) (string, error) {
	stateDir, err := c.userStateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(stateDir, lymdirs.ClaudeTentConfigDirName, account), nil
}

// confinedLaunch returns launched as a session inside tenter runs on it.
// It also returns what the session's launch line does with CLAUDE_CONFIG_DIR.
// The session runs on the account's confined config directory, which the line exports.
// The account's real login stays in launched's own directory, which the result records as its login directory.
// The directory is made ready first, except inside a tent:
// no grant there reaches the real login a stand-in is written from, and the start of that tent made the directory ready.
// A launched account that names no account is the default one.
func (c *Claude) confinedLaunch(launched launchedAccount) (accountEnv, launchedAccount, error) {
	account := launched.Account
	if account == "" {
		account = beamsetting.AccountLegacyDefault
	}
	dir, err := c.tentConfigDir(account)
	if err != nil {
		return accountEnv{}, launchedAccount{}, err
	}
	if !c.insideTent() {
		if err := c.readyTentConfigDir(dir, launched.ConfigDir, account); err != nil {
			return accountEnv{}, launchedAccount{}, err
		}
	}
	return accountEnv{dir: dir}, launchedAccount{ConfigDir: dir, LoginDir: launched.ConfigDir, Account: launched.Account}, nil
}

// tentAccountOf returns launched as a start inside tenter runs on it, its confined config directory ready.
// The program there gets CLAUDE_CONFIG_DIR set to that directory, and the real login file is launched's own.
func (c *Claude) tentAccountOf(launched launchedAccount) (shuttleengine.TentAccount, error) {
	env, confined, err := c.confinedLaunch(launched)
	if err != nil {
		return shuttleengine.TentAccount{}, err
	}
	return shuttleengine.TentAccount{
		Dir:       confined.ConfigDir,
		LoginFile: filepath.Join(confined.LoginDir, credentialsFileName),
		Env:       map[string]string{claudeConfigDirEnv: env.dir},
	}, nil
}

// readyTentConfigDir makes dir ready for a session inside tenter on the account account.
// The account's real login lies in loginDir.
// It creates dir, private to the user, and links into it each entry of the default config directory every account shares.
// When dir holds no Claude Code state it copies the account's, so the session skips Claude Code's first-run setup.
// It makes the directory Claude Code writes its rm wrapper into, so a policy's grant to run the wrapper has a path.
// It then writes dir's stand-in login from the real one, over whatever the last start or a session left there.
// It refuses a real login that holds no OAuth login, naming the verb that logs the account in.
func (c *Claude) readyTentConfigDir(dir, loginDir, account string) error {
	home, err := c.homeDir()
	if err != nil {
		return fmt.Errorf("claudeengine: resolve the home directory for the Claude config directory: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("claudeengine: create the confined config directory %s: %w", dir, err)
	}
	defaultDir := filepath.Join(home, claudeConfigDirName)
	if err := linkSharedEntries(dir, defaultDir); err != nil {
		return err
	}
	stateSource := filepath.Join(loginDir, claudeStateFileName)
	if canonicalConfigDir(loginDir) == canonicalConfigDir(defaultDir) {
		stateSource = filepath.Join(home, claudeStateFileName)
	}
	if err := seedClaudeState(stateSource, filepath.Join(dir, claudeStateFileName)); err != nil {
		return err
	}
	if err := readyRmGuardDir(filepath.Join(dir, rmGuardDirName)); err != nil {
		return err
	}
	return c.writeStandInLogin(filepath.Join(loginDir, credentialsFileName), filepath.Join(dir, credentialsFileName), account)
}

// readyRmGuardDir makes the directory guardDir when absent, replacing anything else that stands there.
// tenter gives a grant on a missing path no rule, and refuses one that passes through a link a session could have made,
// so a link left there would stop every later start on the account.
func readyRmGuardDir(guardDir string) error {
	info, err := os.Lstat(guardDir)
	if err == nil && !info.IsDir() {
		if err := os.Remove(guardDir); err != nil {
			return fmt.Errorf("claudeengine: remove %s, which is no directory: %w", guardDir, err)
		}
	}
	if err := os.MkdirAll(guardDir, 0o700); err != nil {
		return fmt.Errorf("claudeengine: create the directory of Claude Code's rm wrapper: %w", err)
	}
	return nil
}

// seedClaudeState copies the Claude Code state file at source to target when target is missing.
// A missing source copies nothing.
func seedClaudeState(source, target string) error {
	_, err := os.Lstat(target)
	if err == nil {
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("claudeengine: read the Claude Code state %s: %w", target, err)
	}
	err = copyFile(source, target)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("claudeengine: copy the Claude Code state %s to %s: %w", source, target, err)
	}
	return nil
}

// writeStandInLogin writes to target the stand-in of the real login file at real, of the account account.
// The stand-in is the real login's OAuth object alone.
// Both of its tokens are replaced by standInToken, and its expiry lies standInLifetime ahead.
// It is written in one rename, so a session reading target never reads half of it.
// It refuses a real login that does not read or holds no OAuth login, naming the verb that logs the account in;
// no error it returns holds the login's content.
func (c *Claude) writeStandInLogin(real, target, account string) error {
	// The default account has no number the login verb takes.
	if account == beamsetting.AccountLegacyDefault {
		account = "<account>"
	}
	wayForward := "way forward: log the account in with " + c.loginStep(account)
	data, err := os.ReadFile(real)
	if err != nil {
		return fmt.Errorf("claudeengine: read the login %s that a confined session's stand-in stands for: %w; %s", real, err, wayForward)
	}
	var login map[string]json.RawMessage
	var oauth map[string]any
	if json.Unmarshal(data, &login) != nil || json.Unmarshal(login[oauthKey], &oauth) != nil || oauth == nil {
		return fmt.Errorf("claudeengine: the login %s holds no %s object for a confined session's stand-in to stand for; %s", real, oauthKey, wayForward)
	}
	oauth["accessToken"], oauth["refreshToken"] = standInToken, standInToken
	oauth["expiresAt"] = c.now().Add(standInLifetime).UnixMilli()
	standIn, err := json.Marshal(map[string]any{oauthKey: oauth})
	if err != nil {
		return fmt.Errorf("claudeengine: encode the stand-in login: %w", err)
	}
	if err := fsx.AtomicWriteBytes(target, standIn); err != nil {
		return fmt.Errorf("claudeengine: write the stand-in login %s: %w", target, err)
	}
	return nil
}

// accountOfConfigDir returns the account whose config directory is dir, as a launch on it records it.
// That is the registered account whose directory dir is, or else the default account for the default directory.
// It refuses a dir that is neither, naming the verb that registers its account.
func (c *Claude) accountOfConfigDir(dir string) (launchedAccount, error) {
	accounts, err := c.registeredAccounts()
	if err != nil {
		return launchedAccount{}, err
	}
	for _, account := range accounts {
		if canonicalConfigDir(account.configDir) == canonicalConfigDir(dir) {
			_, launched, err := c.accountLaunch(account.number)
			return launched, err
		}
	}
	home, err := c.homeDir()
	if err != nil {
		return launchedAccount{}, fmt.Errorf("resolve the home directory for the Claude config directory: %w", err)
	}
	defaultDir := filepath.Join(home, claudeConfigDirName)
	if canonicalConfigDir(dir) == canonicalConfigDir(defaultDir) {
		return launchedAccount{ConfigDir: defaultDir, Account: beamsetting.AccountLegacyDefault}, nil
	}
	return launchedAccount{}, fmt.Errorf("claudeengine: the config directory %s is no account's registered on this machine; %s; way forward: register its account with `"+accountRegisterAnyCommand+"`",
		dir, registeredNumbersText(accounts))
}
