// tentcredentials.go resolves the paths of lym's and gh's credentials, which no tent may read.
// It also words the refusal of a start whose tent could read one.

package shuttleengine

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// tentCredentials are the paths of the credentials a check start probes for reading.
type tentCredentials struct {
	// dir is lym's per-user credential directory.
	dir string
	// oldPlace holds each token file an older lym left in lym's per-user config directory.
	// Inside a closed area, which cannot list that directory, it holds the paths of fixed name, present or not.
	oldPlace []string
	// areaToken is the token file of the closed area this process runs in; empty outside an area.
	// Inside an area the credential directory cannot be listed, so no walk beneath it finds the file.
	areaToken string
	// ghHosts is gh's hosts file; empty when it does not resolve.
	ghHosts string
}

// resolveTentCredentials answers the credential paths a check start probes for reading.
// Resolving the credential directory first moves into it the token files an older lym left in the config directory.
// A move that fails is logged, and a file it left there is probed with the rest.
// The credential directory is created when absent, so a grant that would reach it once made is found now.
// Every path comes back absolute, the form a check start probes.
// It fails when the credential directory does not resolve or cannot be created.
// Outside a closed area it also fails when the old place cannot be listed.
func resolveTentCredentials() (tentCredentials, error) {
	dir, err := githubclient.CredentialDir()
	if dir == "" {
		return tentCredentials{}, fmt.Errorf("shuttle: resolve lym's credential directory, which no tent may read: %w", err)
	}
	if err != nil {
		logger.Warn("shuttle: a token file an older lym left in lym's config directory did not move to the credential directory, so the check probes it there", "error", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return tentCredentials{}, fmt.Errorf("shuttle: create %s, which no tent may read: %w; way forward: make its parent directory writable for this user", dir, err)
	}
	oldPlace, err := githubclient.OldPlaceTokenFiles()
	if err != nil {
		return tentCredentials{}, fmt.Errorf("shuttle: list the token files an older lym left in lym's config directory, which no tent may read: %w; way forward: make that directory readable for this user", err)
	}
	for i, path := range oldPlace {
		if oldPlace[i], err = absoluteCredentialPath(path); err != nil {
			return tentCredentials{}, err
		}
	}
	credentials := tentCredentials{dir: dir, oldPlace: oldPlace, areaToken: githubclient.AreaTokenFile()}
	if hosts, ok := githubclient.GHHostsFile(); ok {
		if credentials.ghHosts, err = absoluteCredentialPath(hosts); err != nil {
			return tentCredentials{}, err
		}
	}
	return credentials, nil
}

// absoluteCredentialPath answers path, a credential no tent may read, as an absolute path.
// A relative path comes from a relative XDG_CONFIG_HOME or GH_CONFIG_DIR and resolves against the working directory.
func absoluteCredentialPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("shuttle: resolve %s, which no tent may read, to an absolute path: %w; way forward: set XDG_CONFIG_HOME and GH_CONFIG_DIR to absolute paths", path, err)
	}
	return absolute, nil
}

// paths answers the paths to probe for reading:
// the credential directory, each old-place token file, inside an area its token directory and file, and gh's hosts file.
func (c tentCredentials) paths() []string {
	paths := append([]string{c.dir}, c.oldPlace...)
	if c.areaToken != "" {
		paths = append(paths, filepath.Dir(c.areaToken), c.areaToken)
	}
	if c.ghHosts != "" {
		paths = append(paths, c.ghHosts)
	}
	return paths
}

// refusal answers the error that refuses a start whose tent under confinement can read each path of readable.
// stopped names what the refusal stops.
// A token file at the old place has an older lym on the machine to blame, and the rest a grant of the policy.
// A token file at the old place that is a link stays there, since lym moves no link, until it is replaced by the file.
func (c tentCredentials) refusal(confinement tenting.Confinement, readable []string, stopped string) error {
	var oldPlace, linked, granted []string
	for _, path := range readable {
		if !slices.Contains(c.oldPlace, path) {
			granted = append(granted, path)
		} else if info, err := os.Lstat(path); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			linked = append(linked, path)
		} else {
			oldPlace = append(oldPlace, path)
		}
	}
	var ways []string
	if len(oldPlace) > 0 {
		ways = append(ways, fmt.Sprintf("for %s, left in lym's config directory by an older lym, deploy the current lym to every hub of the machine and start again", strings.Join(oldPlace, ", ")))
	}
	if len(linked) > 0 {
		ways = append(ways, fmt.Sprintf("for %s, a link in lym's config directory that lym does not move, replace it with the file it links to and start again", strings.Join(linked, ", ")))
	}
	if len(granted) > 0 {
		ways = append(ways, fmt.Sprintf("for %s, grant no path that covers it in %s, then approve the policy with %s from your own terminal, outside %s", strings.Join(granted, ", "), confinement.GrantsFile(), confinement.ApproveLine(), tenting.Program))
	}
	return fmt.Errorf("shuttle: the %s policy lets the tent read %s, where lym or gh keeps GitHub, Slack or area tokens, so %s; way forward: %s", tenting.Program, strings.Join(readable, ", "), stopped, strings.Join(ways, "; "))
}
