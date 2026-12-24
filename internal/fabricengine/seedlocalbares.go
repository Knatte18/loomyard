// seedlocalbares.go builds the local bare repositories a throwaway hub is cloned from, for either hub layout.

package fabricengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// The directory names of the bares the seeders create, and the one file a seeded code bare's commit holds.
const (
	seededWarpDirName   = "warp-bare"
	seededWeftDirName   = "weft-bare"
	seededOriginDirName = "origin-bare"
	seededReadmeName    = "README"
	seededReadmeText    = "a seeded local warp\n"
	seededCommitAuthor  = "lym"
	seededCommitEmail   = "lym@localhost"
	seededBranch        = "main"
)

// SeedLocalBares creates the bare repositories a two-repository hub is cloned from under dir, which must exist.
// It returns their paths.
// The warp bare holds one commit with a root README on main, and its HEAD names main.
// The weft bare is empty and holds no ref.
func SeedLocalBares(dir string) (warp, weft string, err error) {
	reader := newSnapshotReader("", nil)
	warp = filepath.Join(dir, seededWarpDirName)
	weft = filepath.Join(dir, seededWeftDirName)
	if err := seedReadmeBare(reader, dir, warp); err != nil {
		return "", "", err
	}
	if err := initQuietBare(reader, dir, weft); err != nil {
		return "", "", err
	}
	return warp, weft, nil
}

// SeedLocalOrigin creates the one bare repository a one-repository hub is cloned from under dir, which must exist.
// It returns its path.
// The bare holds one commit with a root README on main, and its HEAD names main.
func SeedLocalOrigin(dir string) (string, error) {
	origin := filepath.Join(dir, seededOriginDirName)
	if err := seedReadmeBare(newSnapshotReader("", nil), dir, origin); err != nil {
		return "", err
	}
	return origin, nil
}

// seedReadmeBare creates a bare repository at bare on main, holding one commit with a root README,
// with background maintenance off.
// cwd is an existing directory to create it from.
func seedReadmeBare(reader *snapshotReader, cwd, bare string) error {
	if err := initQuietBare(reader, cwd, bare); err != nil {
		return err
	}
	return commitReadmeOnMain(gitrepo.NewBare(bare), bare)
}

// initQuietBare creates a bare repository at bare on main, with background maintenance off.
func initQuietBare(reader *snapshotReader, cwd, bare string) error {
	if err := reader.repo(cwd).Init(bare, gitrepo.InitQuery{Bare: true, InitialBranch: seededBranch}); err != nil {
		return fmt.Errorf("init bare repository %s: %w", bare, err)
	}
	repo := gitrepo.NewBare(bare)
	for _, setting := range autoGCOffSettings {
		if err := repo.SetConfig(setting[0], setting[1]); err != nil {
			return fmt.Errorf("configure bare repository %s: %w", bare, err)
		}
	}
	return nil
}

// commitReadmeOnMain creates main in the empty bare repository repo at bare, holding one commit with a root README.
func commitReadmeOnMain(repo *gitrepo.Repo, bare string) error {
	blob, err := repo.WriteBlob([]byte(seededReadmeText))
	if err != nil {
		return fmt.Errorf("write the seeded README in %s: %w", bare, err)
	}
	tree, err := repo.WriteTree([]gitrepo.TreeObjectEntry{{Mode: "100644", Object: blob, Name: seededReadmeName}})
	if err != nil {
		return fmt.Errorf("write the seeded tree in %s: %w", bare, err)
	}
	commit, err := repo.WriteRootCommitAs(tree, "Seed the local warp", seededCommitAuthor, seededCommitEmail)
	if err != nil {
		return fmt.Errorf("commit the seeded tree in %s: %w", bare, err)
	}
	if err := repo.CreateBranchAt(seededBranch, commit); err != nil {
		return fmt.Errorf("point %s at the seeded commit in %s: %w", seededBranch, bare, err)
	}
	return nil
}
