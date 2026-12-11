// gitcredential.go holds the hidden git credential helper that answers git inside an area from the area's token file.

package areacli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/tenting"
)

const (
	// gitCredentialVerb is the verb's name, as the area's git configuration spells it.
	gitCredentialVerb = "git-credential"
	// credentialGet is the one operation of git's credential protocol the helper acts on.
	credentialGet = "get"
	// credentialProtocol is the one protocol the helper answers.
	credentialProtocol = "https"
	// credentialUser is the user name GitHub takes with a token.
	credentialUser = "x-access-token"
)

// gitCredentialCmd returns the hidden `lym area git-credential`.
func gitCredentialCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   gitCredentialVerb + " <operation>",
		Short: "answer git's credential requests from the area's token file",
		Long: `Is the git credential helper of an area. For get over HTTPS to GitHub it prints
the token in the area's token file. It answers no other host, answers nothing
inside a tent, and store and erase do nothing. It runs only inside an area.`,
		Args: cobra.ExactArgs(1),
	}
	return verb(cmd, clihelp.AudienceInternal, func(_ context.Context, out io.Writer, args []string) int {
		if err := answerGitCredential(args[0], cmd.InOrStdin(), out); err != nil {
			return output.Err(out, err.Error())
		}
		return 0
	})
}

// answerGitCredential carries out the credential operation whose attributes request holds, writing any answer to out.
func answerGitCredential(operation string, request io.Reader, out io.Writer) error {
	hubKey, inside, err := areaengine.HostProc().Self()
	if err != nil {
		return err
	}
	if !inside {
		return errors.New("area: `lym area git-credential` runs only inside an area; way forward: run git from a pane of the area")
	}
	if operation != credentialGet {
		return nil
	}
	attributes := map[string]string{}
	lines := bufio.NewScanner(request)
	// A blank line ends the request.
	for lines.Scan() && lines.Text() != "" {
		name, value, _ := strings.Cut(lines.Text(), "=")
		attributes[name] = value
	}
	if err := lines.Err(); err != nil {
		return fmt.Errorf("area: read git's credential request: %w", err)
	}
	if attributes["protocol"] != credentialProtocol || attributes["host"] != gitHost {
		return nil
	}
	// A process inside a tent reads no token: the tent's start made sure the token file is out of its reach.
	if tenting.Inside() {
		return nil
	}
	credentialDir, err := lymCredentialDir()
	if err != nil {
		return err
	}
	token, err := githubclient.ReadAreaToken(areaengine.TokenFile(credentialDir, hubKey))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "username=%s\npassword=%s\n", credentialUser, token)
	return err
}
