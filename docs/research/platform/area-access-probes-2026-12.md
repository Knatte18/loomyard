# The area's network exit and per-session folders, probed on Neve, 2026-12

```yaml
date: 2026-12-05
commit: 1946d5254
by: area-access-probes, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; question 5 is open again:
  `lym area session`, which acted on it, was removed when the area's confinement moved to the tenter module;
  question 4 is acted on, as a background before-tool hook logs each Claude web search and fetch in the hub's web log,
  while the network exit is not built and Multipath TCP passing the port rule is unaddressed.
```

This study tries the mechanisms the closed area's planned network exit and per-session folders rest on,
before either is designed.
The planned exit is a Landlock TCP port rule, a seccomp filter refusing UDP and raw sockets, and one logging proxy.
The per-session folders are a Landlock domain nested inside the hub's.
Questions 1, 2, 3 and 5 ran on Neve, kernel 7.3.0-1007-oem, which answers Landlock ABI 11, with Go 1.26.8.
Question 4 is answered from Claude Code's documentation alone.

The probes are three standalone Go programs and one shell script, under [`area-access-probes/`](area-access-probes/):

- [`confine`](area-access-probes/confine/main.go) sets `no_new_privs`, applies the restrictions its flags name,
  and then runs a command in its place.
  `-tcp-port N` makes Landlock handle `LANDLOCK_ACCESS_NET_CONNECT_TCP` and allow port N alone.
  `-no-udp` installs a filter that refuses `socket` for `SOCK_DGRAM` and `SOCK_RAW` on `AF_INET` and `AF_INET6`,
  with `EPERM`.
  Each `-allow-dir` makes Landlock handle the filesystem rights and grant every right beneath that directory;
  the system directories keep read and execute.
- [`netprobe`](area-access-probes/netprobe/main.go) answers question 1.
- [`proxyprobe`](area-access-probes/proxyprobe/main.go) answers questions 2 and 3.
  It runs a minimal HTTP CONNECT proxy in its own process, outside every ruleset,
  and logs the host and upstream dial time of each connection.
- [`folders.sh`](area-access-probes/folders.sh) answers question 5.

[`run.sh`](area-access-probes/run.sh) built them and ran each three times.
Each run had its own empty directory in a work folder outside the tracked tree and outside every hub's area.
The writer ran them from its own shell.
No hub process was restricted, no Claude session was started, and no lym production code changed.
The raw output of each run is under [`area-access-probes/data/`](area-access-probes/data/),
with the work folder written as `<work>`.
The three runs of each probe agree line for line, bar ports, github.com's address, pids and times.

## Answer in brief

- **Question 1.** The port rule holds for plain TCP.
  A connect to the allowed port succeeds on 127.0.0.1, ::1 and a remote host,
  and a connect to any other port gets `EACCES`, loopback included.
  It does not hold for Multipath TCP:
  a socket made with `IPPROTO_MPTCP` connects to a port the rule does not allow, on loopback and remote alike.
  Neither the area's current filter nor the filter of question 2 refuses such a socket.
- **Question 2.** Besides DNS over UDP, the filter breaks `ping` and Go's own resolver.
  Every name lookup through glibc, curl, git and Go breaks with it, since each resolves over UDP.
  A lookup of `localhost` still works, as `/etc/hosts` answers it.
  Given the proxy in their environment, `curl`, `git ls-remote` over HTTPS and `go mod download` all succeed,
  under the filter alone and under the filter with the port rule.
  DNS over TCP still works under the filter alone; the port rule closes it.
- **Question 3.** The proxy saw `github.com:443` for curl and git,
  and `proxy.golang.org:443` once and `sum.golang.org:443` four times for `go mod download`.
  It sees the host and port of each connection, never the path.
  Its own cost is 44 to 110 µs per connection, measured on loopback.
  For the real programs the median of 20 runs moved by −62 to +29 ms, within the network's own spread.
- **Question 4.** From the docs, not tested: WebSearch runs on Anthropic's side.
  The docs do not say where WebFetch makes its request.
  Claude Code honors `HTTPS_PROXY` for its own traffic, SOCKS excepted.
  A PreToolUse hook receives WebSearch's `query` and WebFetch's `url`.
- **Question 5.** Yes.
  A process inside a hub-wide domain that nests a domain granting only its own worktree
  can then neither read nor write a sibling worktree, nor list the hub root.
  The hub-wide process beside it keeps its access, no later domain widens the narrow one again,
  and its children inherit it.

## 1. Landlock's TCP port rule

`netprobe` listens on two free loopback ports, each on both 127.0.0.1 and ::1,
and resolves github.com outside the ruleset.
It then runs itself through `confine` three times:
with no ruleset, allowing the first loopback port, and allowing 443.
Each time the child connects over TCP to both loopback ports and to ports 443 and 80 of github.com.
It also connects over Multipath TCP to the second loopback port and to port 80 of github.com,
and sends a UDP datagram to the second loopback port.
The outcomes, the same in all three runs:

| connect | no ruleset | ruleset allows the first loopback port | ruleset allows 443 |
|---|---|---|---|
| TCP 127.0.0.1, allowed loopback port | connected | connected | `EACCES` |
| TCP 127.0.0.1, other loopback port | connected | `EACCES` | `EACCES` |
| TCP ::1, allowed loopback port | connected | connected | `EACCES` |
| TCP ::1, other loopback port | connected | `EACCES` | `EACCES` |
| TCP github.com:443 | connected | `EACCES` | connected |
| TCP github.com:80 | connected | `EACCES` | `EACCES` |
| MPTCP 127.0.0.1, other loopback port | connected | connected | connected |
| MPTCP github.com:80 | connected | connected | connected |
| UDP datagram to 127.0.0.1 | sent | sent | sent |

- The rule allows a port, not an address: allowing 443 let the process reach github.com's 443,
  and allowing the proxy's loopback port lets it reach that port on any host that listens there.
- A connect through an `IPPROTO_MPTCP` socket is not checked against the rule on this kernel.
  An area process that makes such a socket reaches every port of every host.
  Go 1.24 and later listen with Multipath TCP by default ([Go 1.24 release notes](https://go.dev/doc/go1.24#net)),
  and a Go dialer uses it when set to;
  curl and git connect over plain TCP unless told otherwise, which no probe here checked.
  Refusing `socket` with protocol `IPPROTO_MPTCP` in the area's filter would close the gap; no probe tried that.
- Landlock's TCP rules leave UDP alone, which question 2's filter covers.

## 2. The filter refusing UDP and raw sockets

`proxyprobe`'s section 1 runs each command with no proxy in its environment,
once under `confine` with no restriction and once with `-no-udp`.
All three runs agree:

| command | no restriction | `-no-udp` |
|---|---|---|
| `getent hosts github.com` | resolves | exit 2, no answer |
| `getent ahosts localhost` | resolves | resolves, from `/etc/hosts` |
| `dig github.com` | resolves | exit 9: `UDP setup with 127.0.0.53#53 ... failed: permission denied` |
| `dig +tcp github.com` | resolves | resolves |
| `ping -c 1 127.0.0.1` | replies | exit 2: `socket: Operation not permitted`; it uses an ICMP datagram socket |
| Go's own resolver, `PreferGo` | resolves | `dial udp 127.0.0.53:53: socket: operation not permitted` |
| `curl https://github.com/` | 200 | exit 6, could not resolve host |
| `git ls-remote https://github.com/golang/example HEAD` | the hash | exit 128, could not resolve host |
| `go mod download rsc.io/quote@v1.5.2` | succeeds | fails at the lookup of proxy.golang.org |

So the filter breaks every name lookup over UDP, every program that needs one, and ICMP ping.
Other UDP protocols, such as NTP, mDNS and QUIC, would break the same way; none was run.
`AF_UNIX` datagram sockets, which the journal uses, are outside the filter's domains.

Section 2 gives the same three programs the proxy in `https_proxy`, `HTTPS_PROXY`, `http_proxy` and `HTTP_PROXY`.
They resolve nothing themselves: each sends the host name to the proxy in its CONNECT request.

| command | `-no-udp` | `-no-udp` and the port rule on the proxy's port |
|---|---|---|
| curl | 200 | 200 |
| git ls-remote | the hash | the hash |
| go mod download | succeeds | succeeds |
| curl, proxy named `localhost` | | 200 |
| curl, no proxy | | exit 6, could not resolve host |
| `dig +tcp`, no proxy | | exit 9: connection to `127.0.0.53#53` failed: permission denied |

The filter has gaps this study did not close or try.
The area's current filter allows `io_uring_setup`,
and an io_uring socket operation makes a socket without the `socket` call.
The filter sees only the `socket` call, so a socket made any other way is outside it.

## 3. The logging proxy

The proxy logs each CONNECT with the tag of the command that was running.
What it saw, the same in all three runs:

| program | connections per run | hosts |
|---|---|---|
| curl | 1 | `github.com:443` |
| git ls-remote over HTTPS | 1 | `github.com:443` |
| go mod download | 5 | `proxy.golang.org:443` once, `sum.golang.org:443` four times |

The proxy sees the host and port from the CONNECT line, not the URL path, which stays inside TLS.

Section 3 times each program 20 times direct, with no restriction and no proxy,
and 20 times through the proxy under the filter and the port rule.
The two kinds alternate.
Each direct run goes through `confine` too, so both take the same exec path.
The time is the whole command's wall time, in milliseconds:

| program | run | direct median | proxied median | difference |
|---|---|---|---|---|
| curl | 1 | 220.2 | 226.6 | +6.4 |
| curl | 2 | 229.4 | 225.1 | −4.3 |
| curl | 3 | 312.9 | 291.3 | −21.6 |
| git | 1 | 523.4 | 499.1 | −24.3 |
| git | 2 | 503.4 | 512.3 | +9.0 |
| git | 3 | 469.7 | 429.5 | −40.2 |
| go | 1 | 487.1 | 425.4 | −61.7 |
| go | 2 | 431.1 | 460.3 | +29.1 |
| go | 3 | 360.4 | 363.8 | +3.4 |

The differences change sign from run to run.
The network spreads single samples by hundreds of milliseconds, so these medians cannot resolve the proxy's own cost.
Section 4 measures that cost on loopback:
20 connects to a local echo server, each with one 1-byte round trip, direct and through the proxy.

| run | direct median | proxied median | added per connection |
|---|---|---|---|
| 1 | 80 µs | 190 µs | 110 µs |
| 2 | 51 µs | 141 µs | 89 µs |
| 3 | 26 µs | 70 µs | 44 µs |

The proxy's upstream dial, which includes its own name lookup, took a median of 19 to 52 ms per program and run.
A direct connection spends that time too, in the client's own lookup and connect.

## 4. Claude Code and the web

Read in the docs on 2026-12-05, not tested.

- **WebSearch runs on Anthropic's side.**
  The [tools reference](https://code.claude.com/docs/en/tools-reference) says WebSearch
  "runs a query against Anthropic's web search backend and returns result titles and URLs".
- **Where WebFetch makes its request is not stated.**
  The [network config](https://code.claude.com/docs/en/network-config) page says it calls `api.anthropic.com`
  for a domain safety check unless `skipWebFetchPreflight` is set.
  The [security](https://code.claude.com/docs/en/security) page says that for most fetches a separate model call
  reads the page, and Claude gets that call's answer.
  The tools reference says WebFetch refuses `localhost` and any host name without a dot.
  None of these pages says whether the page itself is fetched from this machine or from Anthropic's side,
  so whether the area's proxy would see WebFetch's hosts is open until a session is tried.
- **Claude Code honors `HTTPS_PROXY` for its own traffic.**
  The network config page says it "respects standard proxy environment variables".
  It takes the first one set of `https_proxy`, `HTTPS_PROXY`, `http_proxy` and `HTTP_PROXY`,
  honors `NO_PROXY`, and reads them once at startup.
  It does not support SOCKS proxies, and it trusts an extra CA through `NODE_EXTRA_CA_CERTS`.
- **A PreToolUse hook receives the query and the URL.**
  The [hooks](https://code.claude.com/docs/en/hooks) page lists each tool's `tool_input`.
  WebSearch's carries `query`, with `allowed_domains`, `blocked_domains` and `mode`;
  WebFetch's carries `url`, with `prompt` and `offset`.
  These field tables were read through a summary of that page, not verbatim.

## 5. Narrowing a session's folders

`folders.sh` makes `hub/wt-a` and `hub/wt-b`, each holding one file, and a file outside `hub`.
In each case it reads both worktree files and the outside file, writes a new file in each worktree and lists `hub`.
Each `confine -allow-dir` call nests one more domain on top of the one it runs in.
All three runs agree:

| case | read wt-a | read wt-b | read outside | write wt-a | write wt-b | list hub |
|---|---|---|---|---|---|---|
| no domain | ok | ok | ok | ok | ok | ok |
| hub domain | ok | ok | refused | ok | ok | ok |
| hub, then nested on wt-a | ok | refused | refused | ok | refused | refused |
| hub, then nested on wt-b | refused | ok | refused | refused | ok | refused |
| hub, nested on wt-a, then a third domain granting wt-b | refused | refused | refused | refused | refused | refused |
| the hub-wide shell, after its child nested on wt-a | ok | ok | refused | ok | ok | ok |
| a child started by a shell in the wt-a domain | ok | refused | refused | ok | refused | refused |

A refusal is `Permission denied`.
So a process in the hub's domain can narrow itself to its own worktree with no privilege beyond `no_new_privs`,
which the hub's domain already sets.
The narrowing binds only that process and its children, never its parent or siblings.
A later domain can only narrow it further, so a session cannot win back a sibling's folder.

The existing reports under `platform/` already answer part of this:

- [landlock-area-2026-11-23.md](landlock-area-2026-11-23.md) showed by a write
  that a second ruleset cannot widen the first.
- [landlock-trials-2026-12.md](landlock-trials-2026-12.md) showed the same for a grandchild's write.
  It also found that 16 nested domains succeed and the 17th gets `E2BIG`,
  and that a nested process cannot signal its parent.
- [sandboxing-options-2026-10-30.md](sandboxing-options-2026-10-30.md) proposed Landlock as a per-session inner layer
  under the area.

None of them narrowed reads to one worktree beside a sibling, which this probe adds.

What a session's domain must also grant is not tried here.
A git worktree reads its git directory and objects under the prime repository's `.git`, outside the worktree.
A session also needs its account directory, the Bolt checkout parts it reads, the toolchains,
and the module and build caches.
Each of those is a grant the per-session design names.

## Open points

- Multipath TCP: whether refusing `socket` with `IPPROTO_MPTCP` in the area's filter closes it,
  and whether lym's own Go code ever connects over Multipath TCP.
- io_uring: whether the area's filter should refuse `io_uring_setup`,
  since an io_uring socket operation makes a UDP socket past a filter on `socket`.
- WebFetch: whether its request leaves this machine, which only a session behind the proxy would show.
- The port rule allows the proxy's port on every host, so any remote host listening on that port is reachable.
  A proxy port no common service uses narrows that; only a rule on the address would close it.
