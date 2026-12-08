# The kernel with Landlock ABI 9, and how Neve gets it, 2026-11-30

```yaml
date: 2026-11-30
commit: 7e640973a
by: landlock-abi9-kernel-study, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  creel's area groundwork landed with a socket directory per hub and no `SCM_CREDENTIALS` sender
  (`12d67a1ed`, `area-creel-identity`);
  the closed area's Stage 1 was built on this study: its supervisor and socket grants stand,
  while its ABI 9 ruleset and the attach client's restriction were removed from lym,
  the confinement moving to the tenter module.
  Neve now runs 7.3.0-1007-oem, which answers Landlock ABI 11; the probe passed there on 2026-12-05,
  and the area's boot test ran there in full for the first time (`area-abi9-proof`).
```

Which Linux release first has Landlock's pathname Unix-socket right, how an Ubuntu machine gets such a kernel,
how Neve installs it and goes back, and what the closed-area design loses when its seccomp connect filter goes.
The report is a snapshot of package archives, kernel sources and Neve on 2026-11-30.
No kernel was installed and no machine setting changed.

## Answer in brief

- Linux **7.1** is the first mainline release with `LANDLOCK_ACCESS_FS_RESOLVE_UNIX` and Landlock ABI 9.
- Neve (Ubuntu 26.04) gets a signed one from Ubuntu's own archive today: `linux-oem-26.04b`, kernel 7.3.0-1004,
  an OEM kernel.
  The generic HWE kernel with 7.3 is still in `resolute-proposed`.
- Ubuntu 24.04 publishes nothing newer than 7.0.
  OSL-1046 therefore needs an upgrade to 26.04, or an unsupported mainline build.
- Palo Alto's Cortex XDR table for Ubuntu 26.04 lists 7.0.0 kernels only.
  IT has to answer for the agent on OSL-1046 as well as for the kernel.
- With ABI 9 the supervisor's connect decision and creel's new sender identity fall away.
  A grant is fixed when the area starts, though, which the other hubs' creel sockets do not fit today.

## The first release with ABI 9

| Tag | Date | `LANDLOCK_ACCESS_FS_RESOLVE_UNIX` in `include/uapi/linux/landlock.h` | `landlock_abi_version` in `security/landlock/syscalls.c` |
|---|---|---|---|
| v7.0 | 2026-04-12 | absent | 8 |
| v7.1-rc1 | 2026-04-26 | `(1ULL << 16)` | 9 |
| v7.1 | 2026-06-14 | `(1ULL << 16)` | 9 |
| v7.3 | 2026-10 | `(1ULL << 16)` | 11 |

The commit is [`ae97330d1bd6`](https://github.com/torvalds/linux/commit/ae97330d1bd6a97646c2842d117577236cb40913),
"landlock: Control pathname UNIX domain socket resolution by path".
It adds the right and raises the ABI version.
The first tag that holds it is v7.1-rc1, and the first release is v7.1.

What the right does, from the v7.3 header and the v7.1 `security/landlock/fs.c` (read, not measured):

- It restricts `connect()`, and `sendmsg()` with an explicit recipient, to a pathname Unix socket.
  A refusal is `EACCES`.
- It is checked where the kernel looks the socket's path up, so it does not depend on which system call asked.
- A socket created inside the same Landlock domain, or a domain nested in it, stays reachable with no rule.
- A rule can name a directory, which grants every socket below it, or one socket file.

Newer ABIs add rights beside it: a 7.3 kernel reports ABI 11 by its source.
Code that asks for ABI 9 or later covers both.

## How an Ubuntu machine gets the kernel

Every route needs root to install, and a reboot.

| Route | Kernel | Signed for Secure Boot | Security updates | State on 2026-11-30 |
|---|---|---|---|---|
| `linux-oem-26.04b` on 26.04 | 7.3.0-1004.4 | by Canonical | yes, OEM life cycle | in `resolute-updates` and `resolute-security` |
| `linux-generic-hwe-26.04` on 26.04 | 7.3.0-10.10~26.04.1 | by Canonical | yes, once released | `resolute-proposed` only; the released package is 7.0.0-44 |
| release upgrade to 26.10 | 7.3.0-11.12 | by Canonical | until July 2027 | released |
| mainline build from `kernel.ubuntu.com/mainline` | v7.1 to v7.1.13, v7.3.6 and others | no | never | published |
| a kernel built from source | any from v7.1 | no | the builder's own | always possible |

Third-party kernel repositories were not examined.

**The OEM kernel.**
Ubuntu [describes it](https://ubuntu.com/kernel/docs/reference/oem-kernels/) as a derivative for OEM projects,
with a shorter life than the generic kernel, later rolled into an HWE kernel; it is supported on LTS releases only.
Installing through the meta-package keeps updates coming after that move.
Neve is an ASUS Vivobook S14, and nothing checked here says Ubuntu certifies it for this kernel.
The header package of 7.3.0-1004.4, downloaded and unpacked without installing, defines
`LANDLOCK_ACCESS_FS_RESOLVE_UNIX` as `(1ULL << 16)`,
and its configuration has `CONFIG_SECURITY_LANDLOCK=y` and `CONFIG_LSM="landlock,lockdown,yama,integrity,apparmor,bpf"`.
The ABI it reports at run time is unmeasured.

**The HWE kernel.**
Press reports expect 7.3 as the 26.04.2 HWE kernel [in early 2027](https://www.omgubuntu.co.uk/2026/09/ubuntu-2610-kernel-version).
Ubuntu's own life-cycle pages give no date for it.
It is the generic kernel line, so it is the one to prefer for a machine that can wait.

**Ubuntu 26.10.**
It is an interim release with nine months of updates, which ends in July 2027.
It trades an LTS system for the same kernel series 26.04 already offers.

**Mainline builds.**
Ubuntu says they are [not supported, never receive security updates and are not for production](https://ubuntu.com/kernel/docs/reference/mainline-builds/).
The amd64 packages are `linux-image-unsigned-*`, `linux-modules-*` and two header packages.
They carry none of Ubuntu's own kernel patches or its prebuilt out-of-tree modules.

**Ubuntu 24.04.**
`linux-generic-hwe-24.04`, its `-edge` and `linux-oem-24.04d` are all 7.0.0-44,
and Launchpad lists no 7.1, 7.2 or 7.3 HWE or OEM source for 24.04.
A 24.04 machine reaches ABI 9 only by upgrading to 26.04 and then taking a 26.04 route,
or by a mainline or self-built kernel.

### Secure Boot, DKMS modules and the endpoint agent

- **Root** is needed for every route.
  Nothing about ABI 9 itself needs root once the kernel runs.
- **Secure Boot.**
  Ubuntu's kernels boot with it on.
  A mainline or self-built kernel needs it off, or a machine owner key:
  root creates it and enrols it with `mokutil --import`,
  confirms the enrolment at the next boot, and signs every new kernel image with `sbsign`.
- **DKMS and out-of-tree modules**, such as the NVIDIA driver, have to be built for the new kernel.
  Ubuntu publishes prebuilt `linux-modules-nvidia-580` and `-595` packages, open variants included, for 7.3.0-1004-oem.
  Those do not fit a mainline kernel, where DKMS builds against its headers and may fail.
- **Neve** has Secure Boot disabled, has no `dkms` command, and its GPU (`amdgpu`) and Wi-Fi (`rtw89_8852bte`) drivers
  come with the kernel packages.
  It needs no signing step and no module build.
- **OSL-1046** was not reachable for this report.
  Check `mokutil --sb-state`, `dkms status` and `lspci -nnk` there.
- **Cortex XDR.**
  The agent's [Ubuntu 26 x86_64 kernel table](https://cortex-docs.paloaltonetworks.com/linux-kernel-versions/ubuntu/x86_64/26)
  lists 7.0.0 kernels only: no 7.1 or later, and no OEM flavour.
  What the agent does on an unlisted kernel is not stated there.

## Neve today

- Ubuntu 26.04.1 (Kubuntu), running 7.0.0-31-generic; 7.0.0-30, -38 and -44 are installed too.
- `GRUB_DEFAULT` in `/etc/default/grub` names the 7.0.0-31 entry, so a newer kernel is installed but not booted.
  The line was changed on 2026-09-29, and why is not recorded in the file.
  Confirm the reason before replacing it.
- `GRUB_TIMEOUT=0` with a hidden menu.
- Hibernation goes to `/swapfile`, with `resume=` on the kernel command line.

## Install on Neve

Run as the operator, from a terminal.
None of these steps has been run; `apt-get -s install linux-oem-26.04b` simulates ten new packages and no removal.

**A hibernated system resumes only on the kernel that hibernated it.**
Until step 5 has made 7.3 the default, do not hibernate while 7.3 is running, by hand or through a tool:
the next power-on boots 7.0.0-31 and the saved session is lost.

1. Stop the running agents, save open work, and keep the old kernel from being removed as unused:

   ```sh
   uname -r    # 7.0.0-31-generic
   sudo cp -a /etc/default/grub /etc/default/grub.bak-before-7.3
   sudo apt-mark manual linux-image-7.0.0-31-generic linux-modules-7.0.0-31-generic
   ```

2. Install the kernel.
   Read the package list before confirming; stop if it removes anything.

   ```sh
   sudo apt update
   sudo apt install linux-oem-26.04b
   ls /boot/vmlinuz-*-oem
   ```

3. Make the boot menu visible, so a failed boot can be steered by hand.
   Run `sudoedit /etc/default/grub`, set these two lines, leave `GRUB_DEFAULT` as it is, and rebuild the menu:

   ```sh
   GRUB_TIMEOUT_STYLE=menu
   GRUB_TIMEOUT=5
   ```

   ```sh
   sudo update-grub
   ```

4. Boot 7.3 once.
   Set `V` to the version `ls` printed in step 2.

   ```sh
   V=7.3.0-1004-oem
   U=67e3fb0b-1245-4952-a12c-898f604bb7ac
   sudo grep -c "gnulinux-$V-advanced-$U" /boot/grub/grub.cfg    # 1 or more
   sudo grub-reboot "gnulinux-advanced-$U>gnulinux-$V-advanced-$U"
   sudo grub-editenv list                                        # next_entry names the 7.3 entry
   sudo reboot
   ```

   After the reboot, check the kernel, the display, Wi-Fi, sound and suspend, and run the probe
   from the repository root with another hub's tmux socket from `ls /tmp/tmux-$(id -u)`:

   ```sh
   uname -r                         # 7.3.0-1004-oem
   cat /sys/kernel/security/lsm     # holds landlock
   go run docs/research/platform/landlock-resolve-unix-probe/main.go -tmux /tmp/tmux-$(id -u)/<socket>
   ```

5. Make 7.3 the default.
   Run `sudoedit /etc/default/grub` and replace the `GRUB_DEFAULT` line, then `sudo update-grub` and `sudo reboot`.
   - `GRUB_DEFAULT=0` boots the newest installed kernel, so later OEM updates take effect.
     Use it unless the reason for the pin still holds.
   - To pin this one version instead, replace `7.0.0-31-generic` in the existing line with `7.3.0-1004-oem`.
     A later update then installs but does not boot.

6. Hibernate once and resume, to check the swapfile resume on the new kernel.

## Roll back on Neve

- **The one-time boot fails:** power off and on.
  `grub-reboot` holds for one boot, so the machine starts 7.0.0-31.
- **7.3 is the default and fails:** at the boot menu choose "Advanced options", then the 7.0.0-31-generic entry.

To remove 7.3, first restore the saved GRUB file and boot the old kernel:

```sh
sudo cp -a /etc/default/grub.bak-before-7.3 /etc/default/grub
sudo update-grub
sudo reboot
```

Then, with `uname -r` showing 7.0.0-31-generic:

```sh
dpkg -l 'linux-*7.3*' 'linux-*oem-26.04b' | grep '^ii'
sudo apt purge linux-oem-26.04b linux-image-oem-26.04b linux-headers-oem-26.04b \
  linux-image-7.3.0-1004-oem linux-modules-7.3.0-1004-oem linux-main-modules-zfs-7.3.0-1004-oem \
  linux-headers-7.3.0-1004-oem linux-oem-7.3-headers-7.3.0-1004 \
  linux-oem-7.3-tools-7.3.0-1004 linux-tools-7.3.0-1004-oem
sudo update-grub
```

The package names are those of 7.3.0-1004.
If updates have installed a later version, add the names the `dpkg -l` line shows.
The restored file also brings back the hidden menu and the pin on 7.0.0-31.

## The probe and its one run

[`landlock-resolve-unix-probe/main.go`](landlock-resolve-unix-probe/main.go) reports the kernel and its Landlock ABI.
Below ABI 9 it stops there.
From ABI 9 it serves a test socket, connects unrestricted to that socket, another hub's tmux socket, the session bus
and the SSH agent, restricts one thread with the right granted on the test socket alone, and connects again.
It passes when the test socket still connects and the other three return `EACCES`.

The one run, on Neve:

```text
kernel: 7.0.0-31-generic
Landlock ABI: 8
the check cannot run: LANDLOCK_ACCESS_FS_RESOLVE_UNIX needs Landlock ABI 9
```

The part from ABI 9 on compiles and passes `go vet`, and has never run.
Its first run is the one on the upgraded kernel.

## What changes in the closed-area design

This compares the records of `area-seccomp-core` and `area-creel-identity`, as they stood on 2026-11-30, with ABI 9.
D1 to D16 are the design's decision numbers.
All of it is judged from the records and the kernel source; none is measured.

### Four properties that drive the changes

1. **Landlock makes no connect for the client.**
   A server's `SO_PEERCRED` names the connecting process again.
2. **Grants are fixed when the ruleset is applied.**
   There is no decision at each connect, and a later ruleset can only narrow.
3. **A rule binds an existing file or directory.**
   A socket that is recreated is a new file, so a grant on the old socket file no longer covers it.
   A directory rule survives that, and grants every socket below the directory.
4. **Sockets made inside the domain need no rule.**
   The hub's own tmux and creel servers, started inside, are reachable by construction.

### `area-seccomp-core`

| Decision | Verdict | What changes |
|---|---|---|
| D1, domain plus filter | shrinks | the ABI 9 ruleset is the connect barrier |
| D2, area file | mostly stays | `connect` paths become grants, so each must exist at start; the `barrier` key goes with D15 |
| D3, boot and lifetime | shrinks | the start refuses ABI below 9 and no longer asks for seccomp notification or `pidfd_getfd`; no listener; the supervisor need not outlive the server to decide connects; the inside test needs rework, below |
| D4, supervisor decides each connect | falls away | `/proc/<tid>/mem`, `pidfd_getfd`, the address race, TCP and UDP made by the supervisor, `ENOSYS` after a crash, and the datagram-send gap all go |
| D5, allow list | changes | no read at each decision; see below |
| D6, ruleset and attach client | shrinks, with one new grant | the client's filter, listener hand-over, `PR_SET_PTRACER` and the Yama bullet go; the attach scope and environment list stay |
| D7, host-side refusal | stays | |
| D9, memory caps | stays | the bus stays refused, now by granting it nowhere; its "carries the barrier" check needs the new inside test |
| D10, engine config directories | stays | |
| D11, GitHub token | stays | |
| D12, Slack relay | stays | |
| D16, docs | shrinks | the datagram-send non-claim goes; the kernel requirement joins; the TCP, UDP and pseudo-terminal bounds stay |

Details that are more than a deletion:

- **Other hubs' creel sockets (D5, D6).**
  D5 reads the machine record at each decision and checks the socket's name.
  Under Landlock the area can grant only what exists when it starts.
  A directory grant covers a daemon restart,
  but D6 puts an area hub's tmux socket under the same area root as its creel socket,
  so granting that root would grant its tmux server.
  Each hub's creel socket needs a directory that holds nothing else.
  A hub added or newly trusted after the start is reachable only after the area restarts.
- **Sibling domains (D6).**
  The attach client restricts itself separately, so the server's socket was not made in its domain or one below.
  Its ruleset needs a grant on the tmux socket.
- **The supervisor's socket (D6).**
  It is made outside the domain, so it needs a grant, where ABI 8 needed none.
  It has to exist before the launcher builds the ruleset, which D3's order already gives.
- **Broad grants.**
  Only rules meant to allow connects may carry the new right.
  A read grant on `/run` that carried it would open the bus.
- **The inside test (D3, applied by D8).**
  Its barrier half reads the seccomp filter from `/proc/<pid>/status`;
  a Landlock domain has no such field that this report knows of.
  Its other half, the cgroup scope, holds only while no process can leave its scope,
  and the record rests that on the filter refusing `clone3`, which Landlock does not mediate.
  So a decision is needed: keep a small static filter with no supervisor that refuses `clone3` and foreign-ABI calls,
  or find another test.
  The `io_uring_setup` refusal is not needed for either.
- **The subreaper (D3, D9).**
  It no longer serves connects, but D9 accepts a pid only when it descends from the supervisor,
  which an orphan does only under a subreaper.
  It stays unless D9's check changes, and with it the `PATTERN-child-processes` change.

Of the later additions to the record, the `TSYNC_ESRCH` one falls away with the listener, and the others stand.
Its acceptance criteria for the address race, the foreign-ABI and `io_uring_setup` refusals and the closed listener go,
except what a kept `clone3` filter still needs.
The open risk that Cortex XDR disturbs a seccomp listener is replaced by the agent's kernel support above,
and Landlock under the agent is unmeasured.

### `area-creel-identity`

| Piece | Verdict |
|---|---|
| D8: `SO_PASSCRED`, `SO_PASSPIDFD`, sender from `SCM_CREDENTIALS` and `SCM_PIDFD`, the `peerPID` change | falls away; `SO_PEERCRED` names the client. A guard against a reused pid, if still wanted, can use `SO_PEERPIDFD` (Linux 6.5) |
| D8: senders within a hub | unchanged |
| D8: only `deliver` and `confirm` for a peer inside another hub's area | stays: Landlock grants a socket, not a verb. It judges the connecting process, and needs the new inside test |
| D8: area registry, hub directory, shared read lock, each daemon's record entry | stays |
| D8: area-aware creel level | stays, since an older daemon would still serve every verb to an in-area peer; it is read when the area starts, not at each connect |
| D8: no start of another hub's daemon across an area | stays |
| creel socket placement | new: a directory per hub holding only that socket |
| D14: identity lands before the boot | the reason, a sender that reads as the supervisor, is gone; the registry the core part takes from it still comes first |
| D14 step 1: the seccomp probe on OSL-1046 picks the barrier | replaced by the kernel upgrade and the new probe on both machines; reading `/etc/nsswitch.conf` there still matters |
| D14 step 5 and D15: the AppArmor fallback | fall away with the supervisor they were a fallback for |

D15 belongs to the separate AppArmor part, `area-apparmor-barrier`, which falls away whole.
The host-exit verbs of D13 do not depend on the connect filter and stay.

## Questions this leaves

- Will IT accept an OEM kernel on OSL-1046, or only the 7.3 HWE kernel expected in early 2027?
- Does Cortex XDR support the chosen kernel, and what does it do on an unlisted one?
- Why is Neve pinned to 7.0.0-31?
- Does the inside test keep a static `clone3` filter, or change?

## Sources

- Kernel sources at the tags above: <https://github.com/torvalds/linux>
- Package publications: the Launchpad API for the Ubuntu primary archive, and `apt-cache` on Neve
- Ubuntu OEM kernels: <https://ubuntu.com/kernel/docs/reference/oem-kernels/>
- Ubuntu mainline builds: <https://ubuntu.com/kernel/docs/reference/mainline-builds/> and <https://kernel.ubuntu.com/mainline/>
- Ubuntu release cycle: <https://ubuntu.com/about/release-cycle>
- Cortex XDR Linux kernel versions: <https://cortex-docs.paloaltonetworks.com/linux-kernel-versions>
- [sandbox-without-new-kernel-2026-11-23.md](sandbox-without-new-kernel-2026-11-23.md)
  and [landlock-area-2026-11-23.md](landlock-area-2026-11-23.md)
