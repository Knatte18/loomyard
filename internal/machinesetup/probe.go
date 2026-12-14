// probe.go reaches this host: the runner of the programs a check starts and the runner of the install steps.
// It also holds the terminal test, the prompt and the host's other seams.

package machinesetup

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Knatte18/tenter/tenter"
	"golang.org/x/term"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// probeTimeout bounds one probe.
// A program that hangs on its version flag then fails its item instead of stalling the report.
const probeTimeout = 10 * time.Second

// probeWaitDelay bounds the output read once a probe exits or is killed.
// A descendant that keeps the output pipe open would otherwise stall the report past probeTimeout.
const probeWaitDelay = time.Second

// probeDir is the directory a probe runs in.
// A toolchain proxy reads the project files of its directory.
// A probe run where the caller stands could therefore install a toolchain, or fail for one that project names.
const probeDir = "/"

// legacyTIOCSTIPath is the file the kernel shows its legacy TIOCSTI setting in.
const legacyTIOCSTIPath = "/proc/sys/dev/tty/legacy_tiocsti"

// installOutputTail bounds the output an install step returns to its last bytes, which hold its error.
const installOutputTail = 4096

// installQuestion is the question the operator answers before an install.
const installQuestion = "Install? [y/N] "

// HostDeps returns the seams that reach this host: PATH, the home directory, the programs a check runs and the kernel.
// It also fills the terminal, the prompt and the install steps.
// The caller sets LiveHubs, HubNeeds, CheckToken and Accounts.
func HostDeps() Deps {
	return Deps{
		LookPath:       exec.LookPath,
		Home:           os.UserHomeDir,
		IsExecutable:   isExecutableFile,
		Run:            RunProbe,
		GitVersionLine: gitexec.VersionLine,
		LandlockABI:    tenter.LandlockABI,
		LegacyTIOCSTI:  readLegacyTIOCSTI,
		Terminal:       stdioIsTerminal,
		Confirm:        confirmAtTerminal,
		Install:        RunInstall,
		Getenv:         os.Getenv,
	}
}

// RunInstall runs program with args as one install step, waits for it and returns the tail of its output.
// The program runs in the root directory.
// It inherits this process's environment with the NAME=value entries of env added.
// It reads this process's stdin, so sudo can ask for its password.
// Its standard output and standard error show on this process's standard error as it runs.
// That keeps standard output for the verb's result.
// It logs the spawn and the end through the logger.
// The step has no time bound, since a build from source can run for many minutes.
func RunInstall(env []string, program string, args ...string) (string, error) {
	logger.Info("machinesetup: install spawn", "program", program, "args", args)
	cmd := exec.Command(program, args...)
	proc.HideWindow(cmd)
	cmd.Dir = probeDir
	cmd.Env = append(os.Environ(), env...)
	var captured bytes.Buffer
	cmd.Stdin = os.Stdin
	shown := io.MultiWriter(os.Stderr, &captured)
	cmd.Stdout, cmd.Stderr = shown, shown
	err := cmd.Run()
	logger.Info("machinesetup: install end", "program", program, "error", err)
	output := captured.Bytes()
	output = output[max(0, len(output)-installOutputTail):]
	trimmed := strings.TrimSpace(string(output))
	if err != nil {
		return trimmed, fmt.Errorf("%s %s: %w", program, strings.Join(args, " "), err)
	}
	return trimmed, nil
}

// stdioIsTerminal reports whether both this process's stdin and stdout are a terminal.
func stdioIsTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// confirmAtTerminal shows the commands on standard error, asks the install question and reads one answer line from stdin.
// An input that ends before a line is the empty answer.
func confirmAtTerminal(commands []string) (string, error) {
	var prompt strings.Builder
	prompt.WriteString("lym machine setup would run:\n")
	for _, command := range commands {
		fmt.Fprintf(&prompt, "  %s\n", command)
	}
	prompt.WriteString(installQuestion)
	if _, err := io.WriteString(os.Stderr, prompt.String()); err != nil {
		return "", err
	}
	answer, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return answer, nil
}

// RunProbe runs program with args, waits for it and returns its trimmed standard output.
// The program runs in the root directory.
// It inherits this process's environment with the NAME=value entries of env added.
// It logs the spawn and the end through the logger.
// The program reads no input, and one still running at the probe's bound is killed and fails.
func RunProbe(env []string, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	logger.Info("machinesetup: spawn", "program", program, "args", args)
	cmd := exec.CommandContext(ctx, program, args...)
	proc.HideWindow(cmd)
	cmd.Dir = probeDir
	cmd.Env = append(os.Environ(), env...)
	cmd.WaitDelay = probeWaitDelay
	out, err := cmd.Output()
	logger.Info("machinesetup: end", "program", program, "error", err)
	// ErrWaitDelay means the program exited 0 and only a descendant still held the pipe.
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return "", fmt.Errorf("%s %s: %w", program, strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

// isExecutableFile reports whether a regular file with an execute bit stands at path.
func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// readLegacyTIOCSTI returns the trimmed content of the kernel's legacy TIOCSTI setting.
func readLegacyTIOCSTI() (string, error) {
	data, err := os.ReadFile(legacyTIOCSTIPath)
	if err != nil {
		return "", fmt.Errorf("read the kernel's dev.tty.legacy_tiocsti setting: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}
