# Why the first fork of a fan misses its parent's cache

```yaml
date: 2026-12-09
commit: 65a5c6b00
by: fork-cache-miss-cause, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  forks now ask for their role's own prompt-cache lifetime,
  and a role under one hour keeps its gate calls out of its subagents and forks.
```

The [spend study of 2026-12-02](../spend-2026-12-02/report.md) found that the first-spawned fork of each fan
reads only the system prompt and tool prefix from cache and writes the parent's whole context again,
$562.78 of the week's $5,594.76 at API prices.
This study finds why, from the transcripts and from the launch line, and names the change that removes the miss.
No code or config changed.

- **The cause is the forks' one-hour cache lifetime under a parent on five minutes.**
  Every launch line sets `CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL=1h` since `eb8ad64c5` landed on 2026-11-27,
  while the main conversation of every run role asks for `5m`.
  A request that asks for a one-hour lifetime does not read an entry written at five minutes,
  so the first fork finds only the system prompt and tool prefix and writes the rest at one hour;
  every later fork reads that one-hour entry.
- **Before that change no first fork missed; after it nearly all do.**
  Of 1,123 first forks that asked for five minutes, none missed.
  Of 1,590 first forks that asked for one hour under a five-minute parent, 1,507 missed;
  the 83 that hit mostly follow an earlier fan of the same session, whose forks had written one-hour entries.
- **The streaming lead is not the cause.**
  Forks on five minutes started the same way, while the parent still streamed its later Agent calls, and read the parent's whole context.
- **The fix: forks take their parent's lifetime.**
  Set `CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL` to the role's resolved main-conversation lifetime instead of a constant `1h`.
  Over the spend study's week that saves about $678, 12.1% of the week:
  $559.97 of misses and $117.83 of one-hour premium on every other subagent write.
  It gives back the 180-second foreground exemption for forks of five-minute roles, section 4.

## Method

`forkcache.py` beside this report produces every count and price: `python3 -I forkcache.py fans --since 2026-11-01`
and `python3 -I forkcache.py cost --from 2026-12-02 --to 2026-12-08`.
It reads each fork transcript under `<session>/subagents/` in the three config directories' `projects/`.
A fork transcript opens with a `fork-context-ref` line and a copy of the parent's spawning message, then the fork's own requests.
Each transcript line of a request carries `promptCacheRequested`, the cache lifetime the request asked for,
and its usage splits cache writes into five-minute and one-hour tokens.
A fan is the forks one spawning message started, ordered by the time each Agent call reached the transcript.
A fork misses when its first own request reads less than half of the parent's spawning prompt from cache.
The cost mode keeps the spend study's rule, a first request that writes over 50k tokens and reads under a fifth of its prompt.
Dates are UTC days, where the spend study used local days, so its week's figures differ from these by under 1%.
Prices are the rows of `internal/shuttleengine/claudeengine/pricing.go`.

## 1. One fan, read by hand

The Code-Review fan the spend study sampled, session `ly:git-repo-compact-followup-6c90cf:code-burler-review`, 2026-12-08, UTC.
The parent's spawning request asked for five minutes, read 95,014 tokens and wrote 4,697, a prompt of 99,711.
Its four Agent calls reached the transcript between 13:41:46 and 13:42:06 while the response streamed, each fork starting at its call:

| fork | started | first request asked | answered | read | written at one hour |
|---|---|---|---|---|---|
| 1 | 13:41:46.2 | 1h | 13:42:01.1 | 9,766 | 92,076 |
| 2 | 13:41:52.7 | 1h | 13:41:54.3 | 99,711 | 2,344 |
| 3 | 13:41:58.9 | 1h | 13:42:02.3 | 99,711 | 2,222 |
| 4 | 13:42:06.0 | 1h | 13:42:17.5 | 99,711 | 2,498 |

The parent had written its 99,711-token prefix before fork 1 started, yet fork 1 read only the 9,766-token system prompt and tool prefix.
Fork 2 started after fork 1's response had begun and read 99,711, the whole shared context,
from the entry fork 1 had just written at one hour.
The parent's own next request, at five minutes, read the same 99,711 from its own entry.

## 2. The lifetime switch, before and after

Every fan whose spawning message is dated 2026-11-01 or later, by the lifetime the parent's main conversation and the fork's first request asked for.
A `None` is a transcript written by a Claude Code that did not yet record the field.

| parent | fork | position | hit | miss |
|---|---|---|---|---|
| 5m | 5m | first | 1,123 | 0 |
| 5m | 5m | later | 2,687 | 0 |
| 5m | 1h | first | 83 | 1,507 |
| 5m | 1h | later | 4,438 | 42 |
| 1h | 5m | first | 3 | 0 |
| 1h | `None` | first | 16 | 0 |

The five-minute forks run up to 2026-11-27; the one-hour forks start that day, when `eb8ad64c5` landed at 09:48,
and the two kinds share 2026-11-27 because a strand launched before the landing kept its old launch line.
The same roles, prompts and fan shapes ran on both sides of the switch.

Of the 83 one-hour first forks that hit, 81 belong to a session whose earlier fan had already written one-hour entries of a shorter prefix;
of the 1,488 first forks of a session's first one-hour fan, 1 hit.
The 42 later forks that missed started before the first fork's response had begun.

The 3 five-minute forks under a one-hour parent read the parent's context, so the barrier runs one way:
a one-hour request skips five-minute entries, and a five-minute request reads one-hour ones.
The 9,766-token system prompt and tool prefix is read under both lifetimes, in a main session's first request as in a fork's.

## 3. What the miss costs

`forkcache.py cost --from 2026-12-02 --to 2026-12-08`, every subagent transcript, all of them under a parent on five minutes:

| model | first-fork misses | tokens written on a miss | miss cost above a cache read | other one-hour writes | their cost above a five-minute write |
|---|---|---|---|---|---|
| Opus 5.5 | 458 | 52.1M | $406.34 | 18.1M | $54.18 |
| Sonnet 5.5 | 384 | 40.4M | $153.63 | 42.4M | $63.56 |
| Haiku 5.5 | | | | 1.2M | $0.09 |
| **all** | **842** | **92.5M** | **$559.97** | **61.7M** | **$117.83** |

The other one-hour writes are the forks' later turns, the `general-purpose` subagents and helper requests such as compaction:
the variable sets the lifetime of every request outside the main conversation.
A fork on five minutes still writes its own suffix of about 2k tokens, so the miss figure is a ceiling by about 2%.

## 4. The change that removes the miss

Set `CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL` on the launch, resume and open lines to the same lifetime as `CLAUDE_CODE_PROMPT_CACHE_TTL`,
the role's entry in `claude.prompt_cache_ttl_roles` or else `claude.prompt_cache_ttl`,
instead of the constant `subagentPromptCacheTTL` in `internal/shuttleengine/claudeengine/command.go`.
A fork then always asks for its parent's lifetime, so it reads the parent's entries whatever the role.

- **Expected saving: about $678 a week, 12.1% of the spend study's week.**
  The $559.97 of misses go, and the $117.83 of one-hour premium on other subagent writes drops to five-minute prices.
  The roles on one hour in the template, `webster` and `orch`, keep one-hour forks and save nothing.
- **What it gives back.**
  `eb8ad64c5` raised the lifetime so that a fork's foreground Bash call is not moved to the background after 180 seconds,
  which Claude Code does to a background subagent on a five-minute cache.
  From 2026-10-27 to 2026-12-09, 238 subagent transcripts ran `lym gate test`:
  221 under `webster` and 2 under `orch`, both on one hour, which the change leaves as they are;
  4 `weaver` forks, 3 `code-burler-review` forks, 2 `code-burler-fix` forks and 2 of its `general-purpose` subagents,
  and 4 `general-purpose` subagents of `darn`.
  Those 15 would lose the exemption, so a gate call past 180 seconds in such a fork returns early again.
  The fix's task picks for each such role between keeping the call out of its forks and putting the role's main conversation on one hour;
  `claude.keep_warm_cap`, 250 seconds by template, is checked against the role's lifetime, not against the 180 seconds.
- **The change rejected: the run roles' main conversations on one hour.**
  Forks and parent would match, but every main-session write would cost 1.6 times its five-minute price.
  Subagent writes were $892.69 of the week's $2,416.02 of cache writes, so main sessions wrote about $1,523,
  and one hour would add about $914 a week to save the $560.
- **Docs to change with it.**
  The comments on `subagentPromptCacheTTLEnvKey` and `subagentPromptCacheTTL`,
  the claude engine's `doc.go` passage on the variable, and the `keep_warm_cap` comment in `template.yaml`,
  which says that forks run under a one-hour cache.

## 5. Spike fans left out

Two spike fans of three forks each were planned, one with forks on one hour and one on five minutes under a five-minute parent.
They were left out:
the switch of section 2 is the same experiment run on thousands of real fans, so a spike would add little to it.
The cause rests on the transcripts alone.
