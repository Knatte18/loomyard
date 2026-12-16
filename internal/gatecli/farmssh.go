// farmssh.go starts the farm's server over SSH: `lym gate farm start` and the start a gate call runs in the background.
// It also starts the pairing a gate call runs in the background for a hub not yet paired with this machine's farm.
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
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/farmcore"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/peerengine"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// sshProgram is the client that reaches the farm machine.
const sshProgram = "ssh"

// sshConnectSeconds bounds the connect of an SSH start, so a farm machine that is off costs a start no longer.
const sshConnectSeconds = 10

// sshStartBound bounds a whole SSH start: the connect, the written start script and the start of it.
const sshStartBound = 2 * time.Minute

// sshUnreachableExit is ssh's exit code when it reaches no shell on the destination.
const sshUnreachableExit = 255

// The keepalive of the SSH session that carries a farm's connection: a probe every sshAliveSeconds,
// and the session ends once sshAliveCount probes in a row go unanswered.
// The farm machine's sshd probes its clients alike, so a dropped session frees the forward's port there within a minute.
const (
	sshAliveSeconds = 15
	sshAliveCount   = 3
)

// loopbackHost is the IPv4 loopback address.
// Under the SSH transport the farm dials the forward's port at it on the farm machine,
// and a first pairing's listener serves it on this machine.
const loopbackHost = "127.0.0.1"

// forwardUpBound bounds a start's wait for the listener's SSH forward to hold.
const forwardUpBound = 2 * sshConnectSeconds * time.Second

// farmStartLogCap is the size in bytes past which a background start or pairing empties its log before it writes to it.
const farmStartLogCap int64 = 1 << 20

// errFarmUnreachable says the farm machine did not answer over SSH.
var errFarmUnreachable = errors.New("the farm machine does not answer over SSH")

// errFarmKeyRefused says the farm machine answered over SSH and refused this machine's key.
// A farm machine does so until its setup script has authorized the key.
var errFarmKeyRefused = errors.New("refuses this machine's key")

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
// It refuses a destination that logs in as another user than the farm user, root above all:
// the farm's server runs as the farm user, and this machine's key is never authorized for root.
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
	if target.user != lymdirs.FarmUserName {
		return sshTarget{}, fmt.Errorf("the SSH destination %s logs in as %q, and the farm's server runs as the farm user %s, never as root; "+
			"way forward: run `lym gate farm pair --ssh ssh://%s@%s` from the prime, then run the setup script it writes on the farm machine",
			destination, target.user, lymdirs.FarmUserName, lymdirs.FarmUserName, net.JoinHostPort(target.host, target.port))
	}
	return target, nil
}

// The fields of a public key line that the setup script writes, which hold no character a batch or shell line reads.
var (
	sshKeyTypePattern = regexp.MustCompile(`^[a-z0-9@.-]+$`)
	sshKeyDataPattern = regexp.MustCompile(`^[A-Za-z0-9+/]+=*$`)
)

// farmToolPackages are the packages of the tools every farm run needs, whose versions lym checks against a floor.
var farmToolPackages = []string{"git", "tmux"}

// farmSetupPackages returns the OS packages the farm machine's setup script installs for the hub of cfg, each once:
// the tools every farm run needs, the packages gate.farm.packages names,
// and those of the libraries that the toolchains of the hub's farm language and of gate.farm.toolchains' languages load.
// It refuses a name that is no Debian package name, since the name is written into the script.
func farmSetupPackages(cfg gateslot.Config) ([]string, error) {
	packages := slices.Clone(farmToolPackages)
	add := func(names []string) {
		for _, name := range names {
			if !slices.Contains(packages, name) {
				packages = append(packages, name)
			}
		}
	}
	add(cfg.Farm.Packages)
	for _, language := range append([]string{string(farmLanguage(cfg))}, cfg.Farm.Toolchains...) {
		if farm, ok := cfg.Languages.FarmOf(language); ok {
			add(farm.SystemPackages)
		}
	}
	for _, name := range packages {
		if !langtable.IsDebianPackageName(name) {
			return nil, fmt.Errorf("%s names %q, which is no Debian package name; way forward: fix it with `lym config gate --set %s=[...]`, then re-run the same command",
				keyName(gateslot.FarmPackagesKey), name, gateslot.FarmPackagesKey)
		}
	}
	return packages, nil
}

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

// farmSetupTitle names the setup script's keeper window and firewall rule on the farm machine,
// and the logon task an earlier setup registered, which the script now removes.
const farmSetupTitle = "lymfarm SSH"

// farmSetupScript is the Windows batch script for the farm machine's WSL distribution.
// It gives this machine SSH access to that distribution as the unprivileged farm user, and never as root.
// {port} stands for the SSH port, {authorize} for the commands that authorize each key, and {title} for farmSetupTitle.
// {aliveinterval} and {alivecount} stand for sshd's client keepalive.
// {alive} stands for the seconds within which that keepalive ends a session.
// {script} stands for the script's own file name.
// {user}, {install} and {toolchains} stand for the farm user, its install directory and its toolchain parent.
// {ramroot} and {ramsize} stand for its RAM root and that root's size, and {packages} for the OS packages it installs.
// It runs elevated, asking for it when it lacks it.
// The farm runs only while the script's keeper window is open, and nothing the script writes starts it at boot or logon:
// after a reboot the farm stays down until the operator runs the script again.
// It unregisters every scheduled task an earlier setup registered, and names each it removed:
// the task titled farmSetupTitle and any task whose action runs a script of its file name.
// It keeps the WSL VM up under NAT networking with no swap, turns on systemd and keeps Windows drives and programs out.
// It does as root, on the farm machine, every step of the farm that needs root.
// It installs sshd and the packages, and creates the farm user and its directories.
// It has the RAM root mounted for that user at every start of the distribution.
// It authorizes this machine's keys for the farm user alone, with no terminal and no agent but with port forwarding.
// The forwarding serves a hub that reaches the farm over SSH alone: the farm dials a port the hub's session forwards.
// An earlier setup's line for a key is replaced, so a key authorized before forwarding was allowed gains it.
// It removes the key a root-paired setup authorized for root, and stops the farm server that ran as root.
// It runs sshd on the port with no root login and keeps the distribution running in a minimized window.
// sshd binds a remote forward on the loopback alone.
// sshd ends a session whose client stops answering within a minute, so a dropped session's forward frees its port.
// It points the port at WSL's current address, and removes the proxy and firewall rule an earlier port left.
// It also turns hibernation off, so Windows never writes the VM's memory to disk.
// A step that fails leaves the later steps running, and the script then ends saying the setup failed instead of Ready.
// A setting already present in .wslconfig or wsl.conf is left as it is.
// The farm's start probe names one that is wrong.
// The key's restriction names no source address:
// the port proxy hands sshd every connection from the Windows host, so the hub machine's address never reaches it.
const farmSetupScript = `@echo off
rem Sets this Windows machine up as a gate farm that lym reaches over SSH as the farm user {user} in its WSL distribution on port {port}.
rem The hub machine's key is never authorized for root; every step that needs root runs here, from this script.
rem It keeps WSL running while its keeper window is open; nothing starts it at boot or logon,
rem so after a reboot the farm stays down until this script runs again.
net session >nul 2>&1 || (powershell -NoProfile -Command "Start-Process -Verb RunAs -FilePath '%~f0'" & exit /b)
set failed=

rem 1. Keep the WSL VM up when no console holds it, under NAT networking and with no swap.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $nl=[Environment]::NewLine; $f=Join-Path $env:USERPROFILE '.wslconfig'; $t=''; if (Test-Path $f) { $t=[string](Get-Content $f -Raw) }; $added=@(); foreach ($kv in 'networkingMode=nat','vmIdleTimeout=-1','swap=0') { $k=$kv.Split('=')[0]; if ($t -notmatch ('(?m)^\s*'+$k+'\s*=')) { if ($t -notmatch '\[wsl2\]') { $t=$t.TrimEnd()+$nl+'[wsl2]'+$nl }; $t=$t -replace '\[wsl2\]',('[wsl2]'+$nl+$kv); $added+=$kv } }; if ($added) { Set-Content -Path $f -Value $t; Write-Host ('Set '+($added -join ', ')+' in .wslconfig; restarting WSL'); wsl --shutdown }"
if %errorlevel% neq 0 set failed=1

rem 2. Let systemd start sshd, and keep Windows drives and Windows programs out of the distribution.
wsl -u root -e sh -c "set -e; f=/etc/wsl.conf; touch $f; c=0; grep -q '^systemd=true' $f || { printf '\n[boot]\nsystemd=true\n' >>$f; c=1; }; grep -q '^\[automount\]' $f || { printf '\n[automount]\nenabled=false\n' >>$f; c=1; }; grep -q '^\[interop\]' $f || { printf '\n[interop]\nenabled=false\n' >>$f; c=1; }; [ $c = 0 ] || touch /run/lymfarm-restart"
if %errorlevel% neq 0 set failed=1
wsl -u root -e test -f /run/lymfarm-restart && (echo Wrote /etc/wsl.conf; restarting WSL & wsl --shutdown)

rem 3. Install sshd and the packages the farm's runs need: {packages}.
rem    A name that an installed package provides is held, and only what is lacking is installed.
wsl -u root -e sh -c "h=$(dpkg-query -W -f='${db:Status-Status} ${Package}, ${Provides}\n' 2>/dev/null | sed -n 's/^installed //p' | tr ',' '\n' | awk '{print $1}' | cut -d: -f1); m=; for p in {packages}; do echo $h | tr ' ' '\n' | grep -qxF $p || m=$m' '$p; done; command -v sshd >/dev/null || m=$m' openssh-server'; case $m in '') ;; *) apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends $m ;; esac"
if %errorlevel% neq 0 set failed=1

rem 4. Create the farm user {user}, its install directory {install}, its toolchain directory {toolchains} and its RAM root {ramroot}.
rem    The RAM root is a tmpfs of the farm user that /etc/fstab mounts at every start of the distribution.
rem    A farm server still running as root from an earlier setup is stopped, its RAM root mount is dropped,
rem    and its files are handed to {user}.
wsl -u root -e sh -c "set -e; id -u {user} >/dev/null 2>&1 || useradd --create-home --shell /bin/bash {user}; pkill -u root -f '^{install}/' && sleep 2 || true; if mountpoint -q {ramroot} && ! findmnt -no OPTIONS {ramroot} | grep -qw uid=$(id -u {user}); then umount -l {ramroot}; fi; mkdir -p {ramroot}; install -d -o {user} -g {user} -m 0700 {install}; chown -R {user}:{user} {install}; install -d -o {user} -g {user} -m 0755 {toolchains}; grep -q ' {ramroot} ' /etc/fstab || echo tmpfs {ramroot} tmpfs size={ramsize},mode=0700,uid=$(id -u {user}),gid=$(id -g {user}),nosuid,nodev 0 0 >>/etc/fstab; mountpoint -q {ramroot} || mount {ramroot}"
if %errorlevel% neq 0 set failed=1

rem 5. sshd on port {port} with no root login, taking the hub machine's keys for {user} alone, each allowed port forwarding.
rem    A remote forward binds the loopback alone, and a session whose client stops answering ends within {alive} seconds.
rem    The key a root-paired setup authorized for root is removed.
rem    A socket-activated sshd reads the port only after a daemon-reload and a restart of its socket.
wsl -u root -e sh -c "set -e; mkdir -p /etc/ssh/sshd_config.d; printf 'Port {port}\nPermitRootLogin no\nGatewayPorts no\nClientAliveInterval {aliveinterval}\nClientAliveCountMax {alivecount}\n' >/etc/ssh/sshd_config.d/10-lymfarm.conf; [ ! -f /root/.ssh/authorized_keys ] || sed -i '/ lymfarm$/d' /root/.ssh/authorized_keys; h=$(getent passwd {user} | cut -d: -f6); install -d -o {user} -g {user} -m 0700 $h/.ssh; {authorize}chown {user}:{user} $h/.ssh/authorized_keys; chmod 600 $h/.ssh/authorized_keys; systemctl daemon-reload; if systemctl is-enabled --quiet ssh.socket; then systemctl stop ssh && systemctl restart ssh.socket; fi; systemctl enable --now ssh; systemctl restart ssh; ss -ltn | grep -q ':{port} '"
if %errorlevel% neq 0 set failed=1

rem 6. Keep the distribution running in a minimized window titled "{title}", so sshd lives on when this window closes.
rem    Closing that window, or a reboot, stops SSH access until the next run of this script.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $visible=Get-CimInstance Win32_Process -Filter 'Name=''cmd.exe''' | Where-Object { $_.CommandLine -match '{title}' }; if (-not $visible) { Start-Process cmd.exe -ArgumentList '/c title {title} - close this window to stop SSH access to WSL & echo Keeps WSL running so the hub machine reaches sshd on port {port}. & echo Close this window to stop it. & wsl.exe -u root -e sleep infinity' -WindowStyle Minimized; Write-Host 'Started the WSL keeper in the minimized window {title}' } else { Write-Host 'The WSL keeper window {title} is already running' }"
if %errorlevel% neq 0 set failed=1

rem 7. Point port {port} at WSL's current NAT address, which changes at every WSL start.
rem    The proxy and firewall rule of an earlier port are removed first.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $ip=([string](wsl -u root -e hostname -I)).Trim().Split(' ')[0]; if (-not $ip) { Write-Host 'WSL has no address'; exit 1 }; Get-NetFirewallRule -DisplayName '{title} *' -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -ne '{title} {port}' } | ForEach-Object { $old=$_.DisplayName.Substring('{title} '.Length); netsh interface portproxy delete v4tov4 listenport=$old listenaddress=0.0.0.0 | Out-Null; Remove-NetFirewallRule -Name $_.Name }; netsh interface portproxy delete v4tov4 listenport={port} listenaddress=0.0.0.0 | Out-Null; netsh interface portproxy add v4tov4 listenport={port} listenaddress=0.0.0.0 connectport={port} connectaddress=$ip; if ($LASTEXITCODE -ne 0) { exit 1 }; if (-not (Get-NetFirewallRule -DisplayName '{title} {port}' -ErrorAction SilentlyContinue)) { New-NetFirewallRule -DisplayName '{title} {port}' -Direction Inbound -Protocol TCP -LocalPort {port} -Action Allow | Out-Null }; Write-Host ('Pointed port {port} at WSL ' + $ip)"
if %errorlevel% neq 0 set failed=1

rem 8. Keep Windows from writing the VM's memory to disk; turning hibernation off also turns fast startup off.
powercfg /hibernate off
if %errorlevel% neq 0 set failed=1

rem 9. Remove the scheduled tasks an earlier setup registered to start the farm at logon:
rem    the task "{title}" and any task whose action runs a {script}.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $name=[regex]::Escape('{script}'); $old=@(Get-ScheduledTask | Where-Object { $task=$_; $task.TaskName -eq '{title}' -or @($task.Actions | Where-Object { ([string]$_.Execute + ' ' + [string]$_.Arguments) -match $name }).Count -gt 0 }); foreach ($task in $old) { Unregister-ScheduledTask -TaskName $task.TaskName -TaskPath $task.TaskPath -Confirm:$false; Write-Host ('Removed the scheduled task ' + $task.TaskPath + $task.TaskName) }; if (-not $old) { Write-Host 'No scheduled task of an earlier farm setup to remove' }"
if %errorlevel% neq 0 set failed=1

if defined failed (echo Setup failed; see the messages above.) else (echo Ready: the hub machine reaches WSL on port {port} while the window {title} is open.)
pause
`

// renderFarmSetupScript returns the setup script for an sshd on port that takes each of publicKeys for the farm user,
// and that installs packages, with Windows line endings.
// Each key's line replaces any line an earlier setup wrote for it.
func renderFarmSetupScript(port string, publicKeys, packages []string) string {
	var authorize strings.Builder
	for _, key := range publicKeys {
		fmt.Fprintf(&authorize, "{ grep -vF '%s' $h/.ssh/authorized_keys 2>/dev/null || true; echo 'restrict,port-forwarding %s lymfarm'; } >$h/.ssh/authorized_keys.new; "+
			"mv $h/.ssh/authorized_keys.new $h/.ssh/authorized_keys; ", key, key)
	}
	filled := strings.NewReplacer(
		"{aliveinterval}", strconv.Itoa(sshAliveSeconds), "{alivecount}", strconv.Itoa(sshAliveCount), "{alive}", strconv.Itoa(sshAliveSeconds*sshAliveCount),
		"{port}", port, "{authorize}", authorize.String(), "{title}", farmSetupTitle, "{script}", lymdirs.FarmSetupScriptName, "{user}", lymdirs.FarmUserName,
		"{install}", lymdirs.FarmInstallDir, "{toolchains}", lymdirs.FarmToolchainParent,
		"{ramroot}", lymdirs.FarmRAMRootDir, "{ramsize}", lymdirs.FarmRAMRootSize, "{packages}", strings.Join(packages, " "),
	).Replace(farmSetupScript)
	return strings.ReplaceAll(filled, "\n", "\r\n")
}

// renderFarmStartProgram returns the bash program that writes pairing's start script on the farm machine and starts it.
// The script passes the server a slot count of slots when it is above 0.
// The script runs in a session of its own, so it outlives the SSH connection, and its output goes to a log beside it.
// The script and its log lie where farmStartScriptPath names.
func renderFarmStartProgram(pairing farmwire.Pairing, slots int) string {
	quote := shell.Posix().Quote
	script := farmStartScriptPath(pairing)
	return renderInstallProgram(pairing, slots) + "setsid -f bash " + quote(script) + " </dev/null >>" + quote(script+lymdirs.FarmStartLogSuffix) + " 2>&1 #\n"
}

// newFarmPairing returns the pairing a start sends the farm: the hub's token and farm server digest,
// and the candidate addresses the farm dials to reach the listener farm names.
// peer is this machine's name as the farm's policy names it, and origin is the hub's origin repository.
// hostname and addrs read this machine's name and interface addresses.
func newFarmPairing(hubName, peer, origin string, token []byte, digest string, farm gateslot.FarmConfig, hostname func() (string, error), addrs func() ([]net.Addr, error)) (farmwire.Pairing, error) {
	candidates, err := farmCandidates(farm, hostname, addrs)
	if err != nil {
		return farmwire.Pairing{}, err
	}
	return farmwire.Pairing{
		Hub: hubName, Token: hex.EncodeToString(token), SHA256: digest,
		HandshakeVersion: farmwire.HandshakeVersion, InstallDir: lymdirs.FarmInstallDir, Candidates: candidates,
		Peer: peer, Origin: origin,
	}, nil
}

// farmSSHCommand returns the ssh command that runs bash as the farm user at destination, reading its program from stdin.
// It runs in batch mode with a connect bound, and accepts a host key it has not seen before.
func farmSSHCommand(ctx context.Context, destination string) *exec.Cmd {
	return exec.CommandContext(ctx, sshProgram,
		"-o", "BatchMode=yes", "-o", "ConnectTimeout="+strconv.Itoa(sshConnectSeconds), "-o", "StrictHostKeyChecking=accept-new",
		"--", destination, "bash")
}

// farmForwardCommand returns the ssh command of the session that carries a farm's connection to the listener on listen.
// Its reverse forward takes the listener's port on the farm machine's loopback to the listener.
// ssh exits once that forward fails.
// It runs in batch mode with a connect bound and accepts a host key it has not seen before.
// It ends once the farm machine leaves sshAliveCount keepalive probes in a row unanswered.
// Its command prints farmlisten.ForwardReadyLine and then holds while the session's stdin stays open.
// sshd answers the forward's request before it starts that command, so the line follows a forward that holds.
func farmForwardCommand(ctx context.Context, destination, listen string) *exec.Cmd {
	// The config load has checked that listen is host:port.
	host, port, _ := net.SplitHostPort(listen)
	if bindsEveryInterface(host) {
		host = loopbackHost
	}
	forward := net.JoinHostPort(loopbackHost, port) + ":" + net.JoinHostPort(host, port)
	return exec.CommandContext(ctx, sshProgram,
		"-o", "BatchMode=yes", "-o", "ConnectTimeout="+strconv.Itoa(sshConnectSeconds), "-o", "StrictHostKeyChecking=accept-new",
		"-o", "ExitOnForwardFailure=yes", "-o", "ServerAliveInterval="+strconv.Itoa(sshAliveSeconds), "-o", "ServerAliveCountMax="+strconv.Itoa(sshAliveCount),
		"-R", forward, "--", destination, "echo "+farmlisten.ForwardReadyLine+"; exec cat >/dev/null")
}

// awaitFarmForward waits until the live listener of paths records that its SSH forward to destination holds.
// The farm's start script fetches the farm's server through that forward.
// So a start under the SSH transport waits for it.
// It fails once forwardUpBound passes, with the forward's last cause and its way forward.
// It fails at once for a listener that keeps no forward to destination, which drains for the config it no longer serves.
func awaitFarmForward(ctx context.Context, paths farmlisten.Paths, destination string) error {
	deadline := time.Now().Add(forwardUpBound)
	for {
		record, live, err := readListener(paths)
		switch {
		case err != nil:
			return fmt.Errorf("read the farm listener's state: %w; way forward: re-run the same command", err)
		case !live:
			return errors.New("no farm listener is live to keep the SSH forward that carries the farm's connection; way forward: re-run the same command")
		case record.ForwardDestination() != destination:
			return fmt.Errorf("the farm listener keeps no SSH forward to %s, since it started under another %s or %s, and it drains for that; way forward: re-run the same command once it has ended",
				destination, keyName(gateslot.FarmTransportKey), keyName(gateslot.FarmSSHKey))
		case record.Forward.Up:
			return nil
		case time.Now().After(deadline):
			return fmt.Errorf("the SSH forward to %s did not hold within %s: %s", destination, forwardUpBound, record.DownReason(live))
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for the SSH forward to %s: %w; way forward: re-run the same command", destination, ctx.Err())
		case <-time.After(time.Second):
		}
	}
}

// sshRefusal returns the error of a login on destination whose ssh reached no shell there, printed being ssh's stderr.
// A changed host key and a refused key each name their own way forward.
// A refused key's error wraps errFarmKeyRefused.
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
		return fmt.Errorf("the farm machine at %s %w: %s; way forward: run the setup script `lym gate farm pair` writes once more on the farm machine, which authorizes the key, "+
			"and load a key that has a passphrase into an ssh agent, then re-run the same command",
			destination, errFarmKeyRefused, printed)
	}
	return fmt.Errorf("%w at %s: %s", errFarmUnreachable, destination, printed)
}

// startFarmOverSSH starts the farm's server of the hub of location on the farm machine of the hub's chosen peer.
// The peer's destination replaces cfg's SSH destination.
// It refuses while no peer is chosen, with the cause that peerCause words.
// It refuses a hub whose prime has no origin remote, since the pairing names the hub's origin.
// It writes the hub's start script there and starts it.
// While the farm holds no release, the script first fetches this hub's server if the installed one is another build.
// It skips that for a build the farm refused, and otherwise runs the installed one or fetches this hub's.
// While it holds one, the script runs the installed or previous release and fetches nothing.
// The server it runs dials the listener.
// A farm server already running there takes the pairing instead, and the started script ends.
// It removes the hub's kept farm server builds that neither the start nor a connected farm uses.
// It starts the hub's listener first when none runs.
// Under the SSH transport it then waits for the listener's SSH forward to hold, through which the script fetches.
// Unless evenIfConnected is set, a connected farm of the chosen peer with cfg's slot count or more gets no start;
// set, it hands a connected farm's server the pairing again.
// A connected farm that offers fewer slots than cfg names gets a start, so its server drains for the one started.
// It returns a line saying what it did.
// An error wrapping errFarmUnreachable says the farm machine did not answer over SSH.
// A caller holds the farm directory's start lock, so two starts never write the farm's start script at once.
func startFarmOverSSH(ctx context.Context, location *lymcwd.Location, cfg gateslot.Config, evenIfConnected bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, sshStartBound)
	defer cancel()
	cfg, peer := choosePeerFarm(cfg)
	if peer.Bar != farmcore.PeerChosen {
		return "", errors.New(peerCause(peer, cfg))
	}
	if err := ensureFarmListener(location); err != nil {
		return "", fmt.Errorf("start the farm listener: %w; way forward: re-run the same command", err)
	}
	record, live, err := readListener(farmPaths(location))
	if err != nil {
		return "", fmt.Errorf("read the farm listener's state: %w; way forward: re-run the same command", err)
	}
	if live && len(record.Farms) > 0 && !evenIfConnected && record.Farms[0].Peer == peer.Name && offersSlots(record.Farms[0], cfg.Farm.Slots) {
		return fmt.Sprintf("the farm on %s is connected, so nothing was started", record.Farms[0].Machine), nil
	}
	hubName, found := fabricengine.ReadShortname(configDirs(location, true).Board)
	if !found {
		return "", errors.New("the hub has no short name; way forward: record one with `lym fabric shortname <shortname>` from the prime")
	}
	origin, err := fabricengine.HubOriginURL(location.HubPath)
	if err != nil {
		return "", fmt.Errorf("read the hub's origin: %w; way forward: run `git -C <prime> remote add origin <url>` in the hub, then re-run the same command", err)
	}
	// The farm stores the origin and prints it in refusals, so a user and token in it stay here.
	origin = peerengine.StripOriginCredentials(origin)
	machine, err := machinename.Name()
	if err != nil {
		return "", fmt.Errorf("read this machine's name: %w; way forward: re-run the same command", err)
	}
	token, err := readFarmToken(farmTokenPath(location))
	if err != nil {
		return "", err
	}
	binary, err := selfexec.LymBinary()
	if err != nil {
		return "", fmt.Errorf("locate the running lym: %w", err)
	}
	digest, err := keepFarmServer(binary, farmServerBinDir(location))
	if err != nil {
		return "", fmt.Errorf("keep the farm server: %w; way forward: re-run the same command", err)
	}
	inUse := []string{digest}
	if live {
		for _, farm := range record.Farms {
			inUse = append(inUse, farm.BuildID)
		}
	}
	if err := pruneFarmServers(farmServerBinDir(location), inUse); err != nil {
		logger.Warn("gate farm: kept farm server builds that no farm uses stay in the hub", "err", err)
	}
	target, err := resolveSSHTarget(ctx, cfg.Farm.SSH)
	if err != nil {
		return "", err
	}
	pairing, err := newFarmPairing(hubName, machine, origin, token, digest, cfg.Farm, machinename.Hostname, upInterfaceAddrs)
	if err != nil {
		return "", fmt.Errorf("%w; way forward: re-run the same command", err)
	}
	pairing.Farm = peer.Name
	if cfg.Farm.OverSSH() {
		if err := awaitFarmForward(ctx, farmPaths(location), cfg.Farm.SSH); err != nil {
			return "", err
		}
	}

	// The pairing travels on the encrypted connection's stdin alone, never in a command line.
	cmd := farmSSHCommand(ctx, cfg.Farm.SSH)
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
	logPath := farmStartScriptPath(pairing) + lymdirs.FarmStartLogSuffix
	return fmt.Sprintf("started the farm's server at %s, which dials this machine once its start probe passes; its start's output is in %s there",
		cfg.Farm.SSH, logPath), nil
}

// offersSlots reports whether farm, a connected farm, offers at least slots, the run slot count the hub's config names.
// A farm that offers more keeps them, since its server keeps the larger count another paired hub names.
// A count of 0 keeps the farm's own count, which every farm offers.
func offersSlots(farm farmlisten.Farm, slots int) bool {
	return farm.Slots >= slots
}

// farmStartFromHost is the way past a refusal, inside a tent, to start the farm's listener or its server.
const farmStartFromHost = "run `lym gate farm start` from a host shell outside any tent"

// farmStartCmd builds `lym gate farm start`.
func farmStartCmd() *cobra.Command {
	var repin bool
	cmd := &cobra.Command{
		Use:         "start",
		Short:       "start the farm's server over SSH unless a farm is connected",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `start reaches the farm machine of the hub's chosen peer over SSH as the farm user, writes this hub's start script there and starts it.
The chosen peer's destination replaces ` + keyName(gateslot.FarmSSHKey) + `, and start refuses while no peer is chosen, naming the way forward.
A farm that holds a release swaps to another only by update, and the script fetches nothing there.
Otherwise the script fetches this hub's lym from the listener when it needs it, and never a build the farm refused.
It runs a lym only once its probe passes.
start keeps this hub's lym build, and removes the kept builds that no connected farm runs.
A farm server already running there takes the pairing beside the ones it serves.
Under ` + keyName(gateslot.FarmTransportKey) + ` ssh, start first waits for the listener's SSH forward to hold,
since the farm dials and fetches through it; a forward that does not hold is a refusal naming its cause.
start first starts the hub's listener when none runs, and starts nothing while the chosen peer's farm is connected,
unless that farm offers fewer slots than` + keyName(gateslot.FarmSlotsKey) + ` names:
its server then drains, ending once its active runs have, and the server started serves with the new count.
A farm's server keeps the larger count, so hubs that name different counts never replace each other's server.
A lower count holds once the running server is stopped as the farm user on the farm machine and started again.
Concurrent starts run one, and a later one answers that a start runs.
A gate call that may send tier runs to the farm runs start in the background while no farm is connected, at most once a minute.
A gate call inside a tent runs none, and logs a warning when one was due.
--repin makes the listener send the farm a repin naming the release key this machine trusts,
which is the only way the farm's release pin is replaced.
It refuses inside a tent and on a machine that trusts no release key,
and the farm takes the repin only on a connection whose hub's token passed the handshake.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runFarmStart(cmd.Context(), cmd.OutOrStdout(), repin))
			return nil
		},
	}
	cmd.Flags().BoolVar(&repin, "repin", false, "replace the farm's release pin with the key this machine trusts")
	return cmd
}

// runFarmStart starts the farm's server of the hub that contains the seam cwd over SSH, and returns the verb's exit code.
// With repin it also has the hub's listener send the farm this machine's release key to pin.
// A tented process and a machine that trusts no release key are refused that before anything else is read.
func runFarmStart(ctx context.Context, out io.Writer, repin bool) int {
	refuse := func(format string, args ...any) int {
		return output.Err(out, "gate farm start: "+fmt.Sprintf(format, args...))
	}
	if repin {
		if err := hubgeom.RefuseHubDaemonInTent("farm repin", farmStartFromHost); err != nil {
			return refuse("%v", err)
		}
		dirs, err := lymrelease.UserDirs()
		if err != nil {
			return refuse("resolve this machine's state directory: %v; way forward: take the step it names, then re-run the same command", err)
		}
		_, linked, err := lymrelease.Trusted(dirs)
		if err != nil {
			return refuse("read this machine's release trust: %v; way forward: take the step it names, then re-run the same command", err)
		}
		if !linked {
			return refuse("--repin pins the release key this machine trusts, and it trusts none; way forward: run `lym machine release key` " +
				"on the machine that signs releases or `lym machine release trust` on a receiver, then the same command again")
		}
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
	// A barred choice leaves gate.farm.ssh empty for a hub that names only peers, so it is checked before that key is.
	// A hub that names neither key has no peer cause to name.
	namesFarm := cfg.Farm.SSH != "" || len(cfg.Farm.Peers) > 0
	cfg, peer := choosePeerFarm(cfg)
	if namesFarm && peer.Bar != farmcore.PeerChosen {
		return refuse("%s", peerCause(peer, cfg))
	}
	if cfg.Farm.Listen == "" || cfg.Farm.SSH == "" {
		return refuse("%s or %s is empty; way forward: run `lym gate farm pair --ssh ssh://%s@<farm machine>:2222` from the prime",
			keyName(gateslot.FarmListenKey), keyName(gateslot.FarmSSHKey), lymdirs.FarmUserName)
	}
	// A live listener needs no start, so a tented caller may still start the farm's server over SSH.
	if _, live, err := readListener(farmPaths(location)); err != nil {
		return refuse("read the farm listener's state: %v; way forward: re-run the same command", err)
	} else if !live {
		if err := hubgeom.RefuseHubDaemonInTent("farm listener", farmStartFromHost); err != nil {
			return refuse("%v", err)
		}
	}

	farmDir := filepath.Dir(farmPaths(location).Lock)
	if err := os.MkdirAll(farmDir, 0o700); err != nil {
		return refuse("create the farm directory: %v; way forward: re-run the same command", err)
	}
	// Marked ahead of the start lock, so the farm a running start brings up is sent the repin.
	if repin {
		if err := farmlisten.MarkRepin(farmPaths(location)); err != nil {
			return refuse("%v; way forward: re-run the same command", err)
		}
	}
	held, acquired, err := lock.TryAcquireWriteLock(filepath.Join(farmDir, lymdirs.FarmStartLockName))
	if err != nil {
		return refuse("lock the farm's start: %v; way forward: re-run the same command", err)
	}
	if !acquired {
		if repin {
			return refuse("another start of the farm's server runs, so the listener is not asked for the repin; " +
				"way forward: run the same command again once that start ends")
		}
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
	if repin {
		if err := farmlisten.AskRepin(ctx, farmPaths(location)); err != nil {
			return refuse("the farm's listener did not take the repin: %v; "+
				"way forward: run the same command again; the next farm connection sends the repin anyway", err)
		}
	}
	return output.Ok(out, map[string]any{"started": true, "outcome": outcome})
}

// farmStartStamp returns the start stamp in the farm directory of paths.
// Its modification time is when a gate call last started the farm's server.
func farmStartStamp(paths farmlisten.Paths) string {
	return filepath.Join(filepath.Dir(paths.Lock), lymdirs.FarmStartStampName)
}

// lastFarmStart returns when a gate call last started the farm's server of the listener of paths.
// It returns the zero time when none did.
func lastFarmStart(paths farmlisten.Paths) time.Time {
	return stampTime(farmStartStamp(paths))
}

// stampTime returns the modification time of the stamp file at path, the zero time when there is none.
func stampTime(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// touchStamp writes the stamp file at path and dates it now.
func touchStamp(path string, now time.Time) error {
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		return err
	}
	return os.Chtimes(path, now, now)
}

// startDetachedFarmVerb starts `lym gate farm` with args, detached, in the anchor worktree of location.
// Its output goes to the log logName names in the hub's farm directory, emptied first once it passes farmStartLogCap.
func startDetachedFarmVerb(location *lymcwd.Location, logName string, args ...string) error {
	lym, err := selfexec.LymBinary()
	if err != nil {
		return err
	}
	logPath := filepath.Join(filepath.Dir(farmPaths(location).Lock), logName)
	flags := os.O_WRONLY | os.O_CREATE | os.O_APPEND
	if info, err := os.Stat(logPath); err == nil && info.Size() > farmStartLogCap {
		flags |= os.O_TRUNC
	}
	log, err := os.OpenFile(logPath, flags, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(lym, append([]string{"gate", "farm"}, args...)...)
	cmd.Dir = location.AnchorPath()
	cmd.Stdout = log
	cmd.Stderr = log
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	logger.Info("gate farm: started a detached farm verb", "args", args, "pid", cmd.Process.Pid, "log", logPath)
	proc.Reap(cmd)
	return nil
}

// joinFarmInBackground starts `lym gate farm pair` detached in the hub of location when a pairing of the hub is due.
// One is due once peer, the hub's chosen peer, names a destination.
// listed is the hub's gate.farm.peers.
// With it empty, the one farm machine paired with this machine makes a pairing due too.
// That machine's record must name its SSH destination and list a paired hub.
// It is not due while the join stamp dates a pairing a gate call started less than the join retry span ago.
// The pairing takes that destination, so the hub's later calls use the farm the hub is paired with.
// It touches the join stamp first, so the gate calls of the next retry span start none.
// A call that finds a pairing due decides again under the farm directory's join lock, so concurrent calls start one.
// The pairing's output goes to the join log in the hub's farm directory.
// Inside a tent it refuses a due pairing, since the listener the pairing starts would end with the tent's session.
func joinFarmInBackground(location *lymcwd.Location, peer farmcore.PeerChoice, listed []string) error {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return err
	}
	_, unpaired := pairedFarmDestination(stateDir)
	farmDir := filepath.Dir(farmPaths(location).Lock)
	stamp := filepath.Join(farmDir, lymdirs.FarmJoinStampName)
	due := func(now time.Time) bool {
		return farmcore.JoinDue(farmcore.JoinFacts{
			MachinePaired: peer.Name != "" || (len(listed) == 0 && unpaired == nil),
			SinceLastJoin: now.Sub(stampTime(stamp)),
		})
	}
	if !due(time.Now()) {
		return nil
	}
	if err := hubgeom.RefuseHubDaemonInTent("farm pairing", "run `lym gate farm pair` from a host shell outside any tent"); err != nil {
		return err
	}
	if err := os.MkdirAll(farmDir, 0o700); err != nil {
		return err
	}
	held, err := lock.AcquireWriteLock(filepath.Join(farmDir, lymdirs.FarmJoinLockName))
	if err != nil {
		return err
	}
	defer held.Release()
	now := time.Now()
	if !due(now) {
		return nil
	}
	if err := touchStamp(stamp, now); err != nil {
		return err
	}
	return startDetachedFarmVerb(location, lymdirs.FarmJoinLogName, "pair")
}

// startFarmInBackground starts `lym gate farm start` detached when cfg names an SSH destination and a start is due.
// It starts nothing while peer, the call's chosen peer, is barred.
// A start is due while the listener is live with no farm, neither draining nor expecting a lost farm to dial again,
// and no gate call started the server within the start retry span.
// It touches the start stamp first, so the gate calls of the next retry span start none.
// The start's output goes to the start log in the hub's farm directory, emptied first once it passes farmStartLogCap.
// When a start is due inside a tent, it refuses, since the start would end with the tent's session.
func startFarmInBackground(location *lymcwd.Location, cfg gateslot.Config, peer farmcore.PeerChoice) error {
	if cfg.Farm.SSH == "" || peer.Bar != farmcore.PeerChosen {
		return nil
	}
	paths := farmPaths(location)
	record, live, err := readListener(paths)
	if err != nil {
		return err
	}
	stamp := farmStartStamp(paths)
	now := time.Now()
	due := farmcore.StartDue(farmcore.StartFacts{
		// A held farm that names no peer takes no run until a start hands it its name.
		Live: live, FarmConnected: len(record.Farms) > 0 && record.Farms[0].Peer != "", Draining: record.Draining, Redialing: record.Redialing(now),
		SinceLastStart: now.Sub(lastFarmStart(paths)),
	})
	if !due {
		return nil
	}
	if err := hubgeom.RefuseHubDaemonInTent("farm start", farmStartFromHost); err != nil {
		return err
	}
	if err := touchStamp(stamp, now); err != nil {
		return err
	}
	return startDetachedFarmVerb(location, lymdirs.FarmStartLogName, "start")
}
