// Package accountkit seeds a home directory that holds Claude account 1 with a login.
// A test points HOME at the seeded home, or SeedHome makes one and points HOME at it.
// A launch on the auto account pick then runs on account 1, whatever accounts the machine running the test registers.
// SeedNoAccounts gives the tests a machine that registers no account instead.
package accountkit

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

const (
	// AccountDirName is the directory of Claude account 1 under a home.
	AccountDirName = ".claude-account1"
	// CredentialsFileName is the file a logged-in account's directory holds.
	CredentialsFileName = ".credentials.json"
)

// SeedLoggedInAccount makes Claude account 1 under home and logs it in.
// The login is a credentials file alone.
func SeedLoggedInAccount(home string) error {
	accountDir := filepath.Join(home, AccountDirName)
	if err := os.MkdirAll(accountDir, 0o755); err != nil {
		return fmt.Errorf("create the account directory: %w", err)
	}
	if err := os.WriteFile(filepath.Join(accountDir, CredentialsFileName), []byte("{}"), 0o600); err != nil {
		return fmt.Errorf("write the account's login: %w", err)
	}
	return nil
}

// SeedHome points HOME at a new home under the process run directory that holds Claude account 1 with a login.
// Call it from TestMain, before any test reads an account,
// in a test binary that runs its tests through testmain.Main.
func SeedHome() error {
	home, err := lymtemp.MkdirTemp("home")
	if err != nil {
		return fmt.Errorf("create the test home: %w", err)
	}
	if err := SeedLoggedInAccount(home); err != nil {
		return err
	}
	return os.Setenv("HOME", home)
}

// SeedNoAccounts writes an empty account registry into the per-user state that the process run directory holds.
// The home stays the machine's own, so its Go caches stay in use.
// Call it from TestMain, before any test reads an account,
// in a test binary that runs its tests through testmain.Main.
func SeedNoAccounts() error {
	stateHome, err := lymtemp.Dir()
	if err != nil {
		return fmt.Errorf("resolve the process run directory: %w", err)
	}
	dir := filepath.Join(stateHome, standalonestate.LymDirName, lymdirs.ClaudeRegistryDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create the account registry's directory: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, lymdirs.ClaudeRegistryFileName), []byte(`{"numbers":[]}`), 0o644); err != nil {
		return fmt.Errorf("write the empty account registry: %w", err)
	}
	return nil
}
