// farmssh.go starts the farm's server over SSH: `lym gate farm start` and the start a gate call runs in the background.
// It also renders the setup script the farm machine runs once, which gives this machine that SSH access.

package gatecli

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shell"
)

// sshProgram is the client that reaches the farm machine.
const sshProgram = "ssh"

// sshConnectSeconds bounds the connect of an SSH start, so a farm machine that is off costs a start no longer.
const sshConnectSeconds = 10

// sshStartBound bounds a whole SSH start: the connect, the written start script and the start of it.
const sshStartBound = 2 * time.Minute

// sshUnreachableExit is ssh's exit code when it reaches no shell on the destination.
const sshUnreachableExit = 255

// farmRootUser is the user the farm's server runs as, whom the SSH destination must log in as.
const farmRootUser = "root"

// farmStartRetry is how long a gate call leaves the farm's server unstarted after an earlier gate call started it.
const farmStartRetry = time.Minute

// farmStartLogCap is the size in bytes past which a background start empties the start log before it writes to it.
const farmStartLogCap int64 = 1 << 20

// errFarmUnreachable says the farm machine did not answer over SSH.
var errFarmUnreachable = errors.New("the farm machine does not answer over SSH")

// sshTarget is an SSH destination as this machine's ssh resolves it.
type sshTarget struct {
	user string
	host string
	port string
	// identityFiles are the private key files ssh offers, in its order, as `ssh -G` prints them.
	identityFiles []string
}

// parseSSHConfig reads the user, host name, port and identity files from the output of `ssh -G`.
func parseSSHConfig(output string) sshTarget {
	var target sshTarget
	for line := range strings.Lines(output) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch key {
		case "user":
			target.user = value
		case "hostname":
			target.host = value
		case "port":
			target.port = value
		case "identityfile":
			target.identityFiles = append(target.identityFiles, value)
		}
	}
	return target
}

// resolveSSHTarget returns destination as this machine's ssh resolves it, with its config files applied.
// It refuses a destination that logs in as another user than root, since the farm's server runs as root.
func resolveSSHTarget(ctx context.Context, destination string) (sshTarget, error) {
	cmd := exec.CommandContext(ctx, sshProgram, "-G", "--", destination)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	logger.Debug("gate farm: resolving the farm's SSH destination", "destination", destination)
	printed, err := cmd.Output()
	logger.Debug("gate farm: ssh -G ended", "destination", destination, "err", err)
	if err != nil {
		return sshTarget{}, fmt.Errorf("resolve the SSH destination %s with `ssh -G`: %v: %s; way forward: fix the destination with `lym gate farm pair --ssh <destination>` from the prime",
			destination, err, strings.TrimSpace(stderr.String()))
	}
	target := parseSSHConfig(string(printed))
	if target.user != farmRootUser {
		return sshTarget{}, fmt.Errorf("the SSH destination %s logs in as %q, and the farm's server runs as %s; way forward: run `lym gate farm pair --ssh ssh://%s@%s` from the prime",
			destination, target.user, farmRootUser, farmRootUser, net.JoinHostPort(target.host, target.port))
	}
	return target, nil
}

// The fields of a public key line that the setup script writes, which hold no character a batch or shell line reads.
var (
	sshKeyTypePattern = regexp.MustCompile(`^[a-z0-9@.-]+$`)
	sshKeyDataPattern = regexp.MustCompile(`^[A-Za-z0-9+/]+=*$`)
)

// sshPublicKey returns the public key of the first identity file that has a public key file beside it.
// The key comes as its type and base64 text.
// home replaces the leading `~` of an identity file.
// It fails naming the way forward when no identity file has one.
func sshPublicKey(identityFiles []string, home string) (string, error) {
	for _, file := range identityFiles {
		if rest, found := strings.CutPrefix(file, "~/"); found {
			file = filepath.Join(home, rest)
		}
		data, err := os.ReadFile(file + ".pub")
		if err != nil {
			continue
		}
		fields := strings.Fields(string(data))
		if len(fields) >= 2 && sshKeyTypePattern.MatchString(fields[0]) && sshKeyDataPattern.MatchString(fields[1]) {
			return fields[0] + " " + fields[1], nil
		}
	}
	return "", fmt.Errorf("no identity file ssh offers has a public key file beside it: %s; way forward: run `ssh-keygen -t ed25519`, then re-run the same command",
		strings.Join(identityFiles, ", "))
}

// farmSetupTitle names what the setup script creates on the farm machine:
// its keeper window, logon task and firewall rule.
const farmSetupTitle = "lymfarm SSH"

// farmSetupScript is the Windows batch script for the farm machine's WSL distribution.
// It gives this machine SSH access as root to that distribution.
// {port} and {key} stand for the SSH port and this machine's public key, and {title} for farmSetupTitle.
// It runs elevated, asking for it when it lacks it, and registers itself to run again, elevated, at every logon.
// It keeps the WSL VM up under NAT networking with no swap, turns on systemd and keeps Windows drives and programs out.
// It runs sshd on the port and keeps the distribution running in a minimized window.
// It points the port at WSL's current address, and removes the proxy and firewall rule an earlier port left.
// It also turns hibernation off, so Windows never writes the VM's memory to disk.
// A step that fails leaves the later steps running, and the script then ends saying the setup failed instead of Ready.
// A setting already present in .wslconfig or wsl.conf is left as it is.
// The farm's start probe names one that is wrong.
const farmSetupScript = `@echo off
rem Sets this Windows machine up as a gate farm that lym reaches over SSH as root in its WSL distribution on port {port}.
rem It keeps WSL running and registers itself to run again at every logon, so a reboot needs no click.
net session >nul 2>&1 || (powershell -NoProfile -Command "Start-Process -Verb RunAs -FilePath '%~f0'" & exit /b)
set failed=

rem 1. Keep the WSL VM up when no console holds it, under NAT networking and with no swap.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $nl=[Environment]::NewLine; $f=Join-Path $env:USERPROFILE '.wslconfig'; $t=''; if (Test-Path $f) { $t=[string](Get-Content $f -Raw) }; $added=@(); foreach ($kv in 'networkingMode=nat','vmIdleTimeout=-1','swap=0') { $k=$kv.Split('=')[0]; if ($t -notmatch ('(?m)^\s*'+$k+'\s*=')) { if ($t -notmatch '\[wsl2\]') { $t=$t.TrimEnd()+$nl+'[wsl2]'+$nl }; $t=$t -replace '\[wsl2\]',('[wsl2]'+$nl+$kv); $added+=$kv } }; if ($added) { Set-Content -Path $f -Value $t; Write-Host ('Set '+($added -join ', ')+' in .wslconfig; restarting WSL'); wsl --shutdown }"
if %errorlevel% neq 0 set failed=1

rem 2. Let systemd start sshd, and keep Windows drives and Windows programs out of the distribution.
wsl -u root -e sh -c "set -e; f=/etc/wsl.conf; touch $f; c=0; grep -q '^systemd=true' $f || { printf '\n[boot]\nsystemd=true\n' >>$f; c=1; }; grep -q '^\[automount\]' $f || { printf '\n[automount]\nenabled=false\n' >>$f; c=1; }; grep -q '^\[interop\]' $f || { printf '\n[interop]\nenabled=false\n' >>$f; c=1; }; [ $c = 0 ] || touch /run/lymfarm-restart"
if %errorlevel% neq 0 set failed=1
wsl -u root -e test -f /run/lymfarm-restart && (echo Wrote /etc/wsl.conf; restarting WSL & wsl --shutdown)

rem 3. sshd on port {port}, taking the hub machine's key for root.
rem    A socket-activated sshd reads the port only after a daemon-reload and a restart of its socket.
wsl -u root -e sh -c "(command -v sshd >/dev/null || (apt-get update && apt-get install -y openssh-server)) && mkdir -p /etc/ssh/sshd_config.d /root/.ssh && printf 'Port {port}\nPermitRootLogin prohibit-password\n' >/etc/ssh/sshd_config.d/10-lymfarm.conf && (grep -qF '{key}' /root/.ssh/authorized_keys 2>/dev/null || echo '{key} lymfarm' >>/root/.ssh/authorized_keys) && chmod 700 /root/.ssh && chmod 600 /root/.ssh/authorized_keys && systemctl daemon-reload && if systemctl is-enabled --quiet ssh.socket; then systemctl stop ssh && systemctl restart ssh.socket; fi && systemctl enable --now ssh && systemctl restart ssh && ss -ltn | grep -q ':{port} '"
if %errorlevel% neq 0 set failed=1

rem 4. Keep the distribution running in a minimized window titled "{title}", so sshd lives on when this window closes.
rem    Closing that window stops SSH access until the next logon or the next run of this script.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $visible=Get-CimInstance Win32_Process -Filter 'Name=''cmd.exe''' | Where-Object { $_.CommandLine -match '{title}' }; if (-not $visible) { Start-Process cmd.exe -ArgumentList '/c title {title} - close this window to stop SSH access to WSL & echo Keeps WSL running so the hub machine reaches sshd on port {port}. & echo Close this window to stop it. & wsl.exe -u root -e sleep infinity' -WindowStyle Minimized; Write-Host 'Started the WSL keeper in the minimized window {title}' } else { Write-Host 'The WSL keeper window {title} is already running' }"
if %errorlevel% neq 0 set failed=1

rem 5. Point port {port} at WSL's current NAT address, which changes at every WSL start.
rem    The proxy and firewall rule of an earlier port are removed first.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $ip=([string](wsl -u root -e hostname -I)).Trim().Split(' ')[0]; if (-not $ip) { Write-Host 'WSL has no address'; exit 1 }; Get-NetFirewallRule -DisplayName '{title} *' -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -ne '{title} {port}' } | ForEach-Object { $old=$_.DisplayName.Substring('{title} '.Length); netsh interface portproxy delete v4tov4 listenport=$old listenaddress=0.0.0.0 | Out-Null; Remove-NetFirewallRule -Name $_.Name }; netsh interface portproxy delete v4tov4 listenport={port} listenaddress=0.0.0.0 | Out-Null; netsh interface portproxy add v4tov4 listenport={port} listenaddress=0.0.0.0 connectport={port} connectaddress=$ip; if ($LASTEXITCODE -ne 0) { exit 1 }; if (-not (Get-NetFirewallRule -DisplayName '{title} {port}' -ErrorAction SilentlyContinue)) { New-NetFirewallRule -DisplayName '{title} {port}' -Direction Inbound -Protocol TCP -LocalPort {port} -Action Allow | Out-Null }; Write-Host ('Pointed port {port} at WSL ' + $ip)"
if %errorlevel% neq 0 set failed=1

rem 6. Keep Windows from writing the VM's memory to disk; turning hibernation off also turns fast startup off.
powercfg /hibernate off
if %errorlevel% neq 0 set failed=1

rem 7. Run this script again at every logon, elevated and without the closing pause.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $a=New-ScheduledTaskAction -Execute 'cmd.exe' -Argument ('/c ""' + '%~f0' + '"" auto'); $t=New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME; $p=New-ScheduledTaskPrincipal -UserId $env:USERNAME -RunLevel Highest -LogonType Interactive; Register-ScheduledTask -TaskName '{title}' -Action $a -Trigger $t -Principal $p -Force | Out-Null; Write-Host 'Registered the logon task {title}'"
if %errorlevel% neq 0 set failed=1

if defined failed (echo Setup failed; see the messages above.) else (echo Ready: the hub machine reaches WSL on port {port}.)
if /i not "%~1"=="auto" pause
`

// renderFarmSetupScript returns the setup script for an sshd on port that takes publicKey, with Windows line endings.
func renderFarmSetupScript(port, publicKey string) string {
	filled := strings.NewReplacer("{port}", port, "{key}", publicKey, "{title}", farmSetupTitle).Replace(farmSetupScript)
	return strings.ReplaceAll(filled, "\n", "\r\n")
}

// renderFarmStartProgram returns the bash program that writes pairing's start script on the farm machine and starts it.
// The script passes the server a slot count of slots when it is above 0.
// The script runs in a session of its own, so it outlives the SSH connection, and its output goes to a log beside it.
func renderFarmStartProgram(pairing farmwire.Pairing, slots int) string {
	quote := shell.Posix().Quote
	script := path.Join(pairing.InstallDir, lymdirs.FarmStartScriptPrefix+pairing.Hub)
	return renderInstallProgram(pairing, slots) + "setsid -f bash " + quote(script) + " </dev/null >>" + quote(script+lymdirs.FarmStartLogSuffix) + " 2>&1 #\n"
}

// newFarmPairing returns the pairing a start sends the farm: the hub's token and farm server digest,
// and the candidate addresses the farm dials, each with the port of listen.
// hostname and addrs read this machine's name and interface addresses.
func newFarmPairing(hubName string, token []byte, digest, listen string, hostname func() (string, error), addrs func() ([]net.Addr, error)) (farmwire.Pairing, error) {
	candidates, err := farmCandidates(listen, hostname, addrs)
	if err != nil {
		return farmwire.Pairing{}, err
	}
	return farmwire.Pairing{
		Hub: hubName, Token: hex.EncodeToString(token), SHA256: digest,
		HandshakeVersion: farmwire.HandshakeVersion, InstallDir: lymdirs.FarmInstallDir, Candidates: candidates,
	}, nil
}

// sshRefusal returns the error of a start on destination whose ssh reached no shell there, printed being ssh's stderr.
// A changed host key and a refused key each name their own way forward.
// Every other cause returns an error wrapping errFarmUnreachable.
func sshRefusal(destination string, target sshTarget, printed string) error {
	switch {
	case strings.Contains(printed, "Host key verification failed"):
		// known_hosts names a host on another port than ssh's own in brackets.
		known := target.host
		if target.port != "22" {
			known = "[" + target.host + "]:" + target.port
		}
		return fmt.Errorf("ssh refuses the host key of %s: %s; way forward: when the farm machine's distribution was reinstalled, remove the old key with `ssh-keygen -R '%s'`, then re-run the same command",
			destination, printed, known)
	// The bracket tells a refused login from a connect the system denies, which names no authentication methods.
	case strings.Contains(printed, "Permission denied ("):
		return fmt.Errorf("the farm machine at %s refuses this machine's key: %s; way forward: run the setup script `lym gate farm pair` writes once more on the farm machine, which authorizes the key, "+
			"and load a key that has a passphrase into an ssh agent, then re-run the same command",
			destination, printed)
	}
	return fmt.Errorf("%w at %s: %s", errFarmUnreachable, destination, printed)
}

// startFarmOverSSH starts the farm's server of the hub of location on the farm machine at cfg's SSH destination.
// It writes the hub's start script there and starts it.
// The script runs the installed farm server, or fetches this hub's from the listener, and that server dials the listener.
// A farm server already running there takes the pairing instead, and the started script ends.
// It starts the hub's listener first when none runs.
// Unless evenIfConnected is set, it starts nothing while a connected farm offers cfg's slot count or more;
// set, it hands a connected farm's server the pairing again.
// A connected farm that offers fewer slots than cfg names gets a start, so its server drains for the one started.
// It returns a line saying what it did.
// An error wrapping errFarmUnreachable says the farm machine did not answer over SSH.
// A caller holds the farm directory's start lock, so two starts never write the farm's start script at once.
func startFarmOverSSH(ctx context.Context, location *lymcwd.Location, cfg gateslot.Config, evenIfConnected bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, sshStartBound)
	defer cancel()
	if err := ensureFarmListener(location); err != nil {
		return "", fmt.Errorf("start the farm listener: %w; way forward: re-run the same command", err)
	}
	record, live, err := readListener(farmPaths(location))
	if err != nil {
		return "", fmt.Errorf("read the farm listener's state: %w; way forward: re-run the same command", err)
	}
	if live && len(record.Farms) > 0 && !evenIfConnected && offersSlots(record.Farms[0], cfg.Farm.Slots) {
		return fmt.Sprintf("the farm on %s is connected, so nothing was started", record.Farms[0].Machine), nil
	}
	hubName, found := fabricengine.ReadShortname(configDirs(location, true).Board)
	if !found {
		return "", errors.New("the hub has no short name; way forward: record one with `lym fabric shortname <shortname>` from the prime")
	}
	token, err := readFarmToken(farmTokenPath(location))
	if err != nil {
		return "", err
	}
	binary, err := selfexec.FarmBinary()
	if err != nil {
		return "", fmt.Errorf("locate %s: %w", selfexec.FarmBinaryName, err)
	}
	digest, err := keepFarmServer(binary, farmServerBinDir(location))
	if err != nil {
		return "", fmt.Errorf("keep the farm server: %w; way forward: re-run the same command", err)
	}
	target, err := resolveSSHTarget(ctx, cfg.Farm.SSH)
	if err != nil {
		return "", err
	}
	pairing, err := newFarmPairing(hubName, token, digest, cfg.Farm.Listen, machinename.Hostname, upInterfaceAddrs)
	if err != nil {
		return "", fmt.Errorf("%w; way forward: re-run the same command", err)
	}

	// The pairing travels on the encrypted connection's stdin alone, never in a command line.
	cmd := exec.CommandContext(ctx, sshProgram,
		"-o", "BatchMode=yes", "-o", "ConnectTimeout="+strconv.Itoa(sshConnectSeconds), "-o", "StrictHostKeyChecking=accept-new",
		"--", cfg.Farm.SSH, "bash")
	cmd.Stdin = strings.NewReader(renderFarmStartProgram(pairing, cfg.Farm.Slots))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	logger.Info("gate farm: starting the farm's server over SSH", "destination", cfg.Farm.SSH)
	err = cmd.Run()
	logger.Info("gate farm: the SSH start ended", "destination", cfg.Farm.SSH, "exit", cmd.ProcessState.ExitCode(), "err", err)
	var exited *exec.ExitError
	switch {
	case errors.As(err, &exited) && exited.ExitCode() == sshUnreachableExit:
		return "", sshRefusal(cfg.Farm.SSH, target, strings.TrimSpace(stderr.String()))
	case err != nil:
		return "", fmt.Errorf("the start on %s failed: %v: %s; way forward: fix the cause it names on the farm machine, then re-run the same command",
			cfg.Farm.SSH, err, strings.TrimSpace(stderr.String()))
	}
	logPath := path.Join(pairing.InstallDir, lymdirs.FarmStartScriptPrefix+pairing.Hub+lymdirs.FarmStartLogSuffix)
	return fmt.Sprintf("started the farm's server at %s, which dials this machine once its start probe passes; its start's output is in %s there",
		cfg.Farm.SSH, logPath), nil
}

// offersSlots reports whether farm, a connected farm, offers at least slots, the run slot count the hub's config names.
// A farm that offers more keeps them, since its server keeps the larger count another paired hub names.
// A count of 0 keeps the farm's own count, which every farm offers.
func offersSlots(farm farmlisten.Farm, slots int) bool {
	return farm.Slots >= slots
}

// farmStartCmd builds `lym gate farm start`.
func farmStartCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "start",
		Short:       "start the farm's server over SSH unless a farm is connected",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `start reaches the farm machine at ` + keyName(gateslot.FarmSSHKey) + ` over SSH as root, writes this hub's start script there and starts it.
The script runs the installed lymfarm once its probe passes, and otherwise fetches this hub's from the listener by its SHA-256.
A farm server already running there takes the pairing beside the ones it serves.
start first starts the hub's listener when none runs, and starts nothing while a farm is connected,
unless that farm offers fewer slots than ` + keyName(gateslot.FarmSlotsKey) + ` names:
its server then drains, ending once its active runs have, and the server started serves with the new count.
A farm's server keeps the larger count, so hubs that name different counts never replace each other's server.
A lower count holds once the running server is stopped as root on the farm machine and started again.
Concurrent starts run one, and a later one answers that a start runs.
A gate call that may send tier runs to the farm runs start in the background while no farm is connected, at most once a minute.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runFarmStart(cmd.Context(), cmd.OutOrStdout()))
			return nil
		},
	}
}

// runFarmStart starts the farm's server of the hub that contains the seam cwd over SSH, and returns the verb's exit code.
func runFarmStart(ctx context.Context, out io.Writer) int {
	refuse := func(format string, args ...any) int {
		return output.Err(out, "gate farm start: "+fmt.Sprintf(format, args...))
	}
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return refuse("cannot read the working directory: %v; way forward: re-run the same command", err)
	}
	location, inHub, err := resolveHub(cwd)
	if err != nil {
		return refuse("%v; way forward: re-run the same command", err)
	}
	if !inHub {
		return refuse("no hub contains %s; way forward: run it from a directory inside the hub's worktrees", cwd)
	}
	cfg, err := gateslot.LoadConfig(configDirs(location, true))
	if err != nil {
		return refuse("cannot read the hub's gate config: %v; way forward: take the step it names, then re-run the same command", err)
	}
	if !cfg.Farm.Enabled {
		return refuse("%s is false; way forward: run `lym config gate --set %s=true` from the prime%s", keyName(gateslot.FarmEnabledKey), gateslot.FarmEnabledKey, roleClause)
	}
	if cfg.Farm.Listen == "" || cfg.Farm.SSH == "" {
		return refuse("%s or %s is empty; way forward: run `lym gate farm pair --ssh ssh://root@<farm machine>:2222` from the prime",
			keyName(gateslot.FarmListenKey), keyName(gateslot.FarmSSHKey))
	}

	farmDir := filepath.Dir(farmPaths(location).Lock)
	if err := os.MkdirAll(farmDir, 0o700); err != nil {
		return refuse("create the farm directory: %v; way forward: re-run the same command", err)
	}
	held, acquired, err := lock.TryAcquireWriteLock(filepath.Join(farmDir, lymdirs.FarmStartLockName))
	if err != nil {
		return refuse("lock the farm's start: %v; way forward: re-run the same command", err)
	}
	if !acquired {
		return output.Ok(out, map[string]any{"started": false, "outcome": "another start of the farm's server runs"})
	}
	defer held.Release()
	if err := runproc.Register(fabriclayout.RunProcDir(location.HubPath), runproc.HubOwner, runproc.SelfRecord(runproc.RoleFarmStarter)); err != nil {
		logger.Warn("gate farm start: could not register the start as a hub process", "err", err)
	}

	outcome, err := startFarmOverSSH(ctx, location, cfg, false)
	switch {
	case errors.Is(err, errFarmUnreachable):
		return refuse("%v; way forward: check that the farm machine is on and has run the setup script `lym gate farm pair` writes, then re-run the same command", err)
	case err != nil:
		return refuse("%v", err)
	}
	return output.Ok(out, map[string]any{"started": true, "outcome": outcome})
}

// farmStartDue reports whether a gate call starts the farm's server over SSH.
// The listener that wrote record must be live and hold no farm.
// It must neither drain nor expect a lost farm to dial again.
// The last start, at last, must lie farmStartRetry or more before now.
func farmStartDue(record farmlisten.State, live bool, last, now time.Time) bool {
	return live && len(record.Farms) == 0 && !record.Draining && !record.Redialing(now) && now.Sub(last) >= farmStartRetry
}

// farmStartStamp returns the start stamp in the farm directory of paths.
// Its modification time is when a gate call last started the farm's server.
func farmStartStamp(paths farmlisten.Paths) string {
	return filepath.Join(filepath.Dir(paths.Lock), lymdirs.FarmStartStampName)
}

// lastFarmStart returns when a gate call last started the farm's server of the listener of paths.
// It returns the zero time when none did.
func lastFarmStart(paths farmlisten.Paths) time.Time {
	info, err := os.Stat(farmStartStamp(paths))
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// startFarmInBackground starts `lym gate farm start` detached when cfg names an SSH destination and farmStartDue holds.
// It touches the start stamp first, so the gate calls of the next farmStartRetry start none.
// The start's output goes to the start log in the hub's farm directory, emptied first once it passes farmStartLogCap.
func startFarmInBackground(location *lymcwd.Location, cfg gateslot.Config) error {
	if cfg.Farm.SSH == "" {
		return nil
	}
	paths := farmPaths(location)
	record, live, err := readListener(paths)
	if err != nil {
		return err
	}
	farmDir := filepath.Dir(paths.Lock)
	stamp := farmStartStamp(paths)
	now := time.Now()
	if !farmStartDue(record, live, lastFarmStart(paths), now) {
		return nil
	}
	if err := os.WriteFile(stamp, nil, 0o600); err != nil {
		return err
	}
	if err := os.Chtimes(stamp, now, now); err != nil {
		return err
	}
	lym, err := selfexec.LymBinary()
	if err != nil {
		return err
	}
	logPath := filepath.Join(farmDir, lymdirs.FarmStartLogName)
	flags := os.O_WRONLY | os.O_CREATE | os.O_APPEND
	if info, err := os.Stat(logPath); err == nil && info.Size() > farmStartLogCap {
		flags |= os.O_TRUNC
	}
	log, err := os.OpenFile(logPath, flags, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(lym, "gate", "farm", "start")
	cmd.Dir = location.AnchorPath()
	cmd.Stdout = log
	cmd.Stderr = log
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	logger.Info("gate farm: started a start of the farm's server over SSH", "pid", cmd.Process.Pid, "log", logPath)
	proc.Reap(cmd)
	return nil
}
