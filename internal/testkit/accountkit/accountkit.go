// Package accountkit seeds a home directory that holds Claude account 1 with a login.
// A test points HOME at the seeded home, or SeedHome makes one and points HOME at it.
// A launch on the auto account pick then runs on account 1, whatever accounts the machine running the test registers.
package accountkit

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lymtemp"
)

const (
	// AccountDirName is the directory of Claude account 1 under a home.
	AccountDirName = ".claude-account1"
	// CredentialsFileName is the file a logged-in account's directory holds.
	CredentialsFileName = ".credentials.json"
)

// SeedLoggedInAccount makes Claude account 1 under home and logs it in.
// The login is a credentials file alone, which is all the account pick reads.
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
// A test binary calls it from TestMain, before any test reads an account.
// testmain.Main points the per-user state directory at that run directory.
// It does so through XDG_STATE_HOME, or on Windows through LOCALAPPDATA.
// The empty account registry there seeds itself from HOME on its first read.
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
