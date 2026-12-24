// skipenv.go holds ApplySkipEnv, which folds the BOARD_SKIP_* environment variables into a board Config.
//
// It is the one place BOARD_SKIP_GIT and BOARD_SKIP_PUSH are read.

package boardengine

import "os"

// ApplySkipEnv returns cfg with SkipGit set when the BOARD_SKIP_GIT environment variable is 1,
// and with SkipPush set when the BOARD_SKIP_PUSH environment variable is 1.
// Any other value of either variable leaves its field as cfg had it.
func ApplySkipEnv(cfg Config) Config {
	if os.Getenv("BOARD_SKIP_GIT") == "1" {
		cfg.SkipGit = true
	}
	if os.Getenv("BOARD_SKIP_PUSH") == "1" {
		cfg.SkipPush = true
	}
	return cfg
}
