# apt-get recordings

The answers of the real `apt-get` that the farm server's installer stand-in gives, and that its readers run over.
A test may pick, order and cut these recordings; none is edited.

Recorded as root in WSL2 on Septim on 2026-12-01, over SSH, by the script below.
The machine is described by the files beside the answers:

- `apt-version`: `apt-get --version | head -1`, which printed `apt 3.2.1 (amd64)`.
- `os-release`: `grep VERSION= /etc/os-release`, Ubuntu 26.04.1 LTS (Resolute Raccoon).
- `uname`: `uname -r`, `6.6.87.2-microsoft-standard-WSL2`.
- `date`: `date -u` at the end of the recording.
- `wsl.conf`: `cat /etc/wsl.conf`, the distribution's WSL settings as the file holds them.

jq, libjq1 and libonig5 were purged first, so the install answer is that of a fresh install.
Each answer directory holds the command's `stdout`, `stderr` and `exit`, its exit code.

| Answer | Command | While |
|---|---|---|
| `update` | `apt-get update` | nothing else ran |
| `held-update` | `apt-get update` | a second `apt-get -o 'APT::Update::Pre-Invoke::=sleep 120' update` held the lists lock |
| `held-install` | `env DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=0 install -y --no-install-recommends jq` | a second `apt-get -o 'DPkg::Pre-Invoke::=sleep 120' install --reinstall -y base-files` held the dpkg frontend lock |
| `install` | `env DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 install -y --no-install-recommends jq` | nothing else ran |
| `simulate-missing` | `apt-get -s install lym-no-such-package` | nothing else ran; recorded later the same day, at 18:19 UTC, on the same machine, as `cd simulate-missing && apt-get -s install lym-no-such-package >stdout 2>stderr; echo $? >exit` |

The script, run as root:

```sh
set -u
apt-get purge -y jq libjq1 libonig5 >/root/purge.log 2>&1
mkdir -p /root/apt-get && cd /root/apt-get
rec() { d=$1; shift; mkdir -p "$d"; ( cd "$d" && "$@" >stdout 2>stderr; echo $? >exit ); }
rec update apt-get update
apt-get -o 'APT::Update::Pre-Invoke::=sleep 120' update >/dev/null 2>&1 &
sleep 5
rec held-update apt-get update
wait
apt-get -o 'DPkg::Pre-Invoke::=sleep 120' install --reinstall -y base-files >/dev/null 2>&1 &
sleep 20
rec held-install env DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=0 install -y --no-install-recommends jq
wait
rec install env DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 install -y --no-install-recommends jq
apt-get --version | head -1 >apt-version
grep VERSION= /etc/os-release >os-release
uname -r >uname
date -u >date
cat /etc/wsl.conf >wsl.conf 2>&1
```
