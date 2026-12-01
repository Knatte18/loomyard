# Recorded proc files

Each file is the unedited output of one command, run on 2026-12-01 under Linux kernel 7.0.0-31-generic (`uname -r`).
The area-scope cgroup files were recorded under systemd 259 (259.5-0ubuntu3.4).

| File | Command | What it records |
| --- | --- | --- |
| `status-no-filter.txt` | `cat /proc/self/status` | A process with `Seccomp_filters:` 0. |
| `status-with-filters.txt` | `cat /proc/1020/status`, the `bluetoothd` service | A process with `Seccomp_filters:` 5. |
| `cgroup-session-scope.txt` | `cat /proc/1788/cgroup`, a login session's process | A cgroup v2 line of a `session-<n>.scope`. |
| `cgroup-lym-pane-scope.txt` | `cat /proc/self/cgroup` in a pane's shell | A cgroup v2 line of a scope that belongs to no area. |
| `cgroup-area-pane-scope.txt` | `systemd-run --user --quiet --scope --unit=lym-area-lym-hub-0123abcd-pane-42 cat /proc/self/cgroup` | A cgroup v2 line of an area scope of key `lym-hub-0123abcd`. |
| `cgroup-other-area-scope.txt` | `systemd-run --user --quiet --scope --unit=lym-area-lym-hub-ffffffff-pane-42 cat /proc/self/cgroup` | A cgroup v2 line of an area scope of key `lym-hub-ffffffff`. |
| `cgroup-area-deleted-scope.txt` | `cat /proc/<pid>/cgroup` of a `systemd-run --user --quiet --scope --unit=lym-area-lym-hub-0123abcd-pane-43 true` child that its parent does not reap until after the read | A cgroup v2 line of an area scope of key `lym-hub-0123abcd` marked ` (deleted)`. |
| `cgroup-other-area-deleted-scope.txt` | `cat /proc/<pid>/cgroup` of a `systemd-run --user --quiet --scope --unit=lym-area-lym-hub-ffffffff-pane-43 true` child that its parent does not reap until after the read | A cgroup v2 line of an area scope of key `lym-hub-ffffffff` marked ` (deleted)`. |
| `cgroup-hubregistry-pane-scope.txt` | `systemd-run --user --quiet --scope --unit=lym-area-lym-hub-a54b0b42-pane-42 cat /proc/self/cgroup` | A cgroup v2 line of an area scope of key `lym-hub-a54b0b42`. |

No cgroup without a v2 line is recorded, since this host has no v1 hierarchy.
