// Package claudeengine is the Claude adapter behind shuttleengine.Engine.
// All Claude-specific knowledge lives here and nowhere else:
// CLI flags, the settings.json hook schema, TUI startup and trust markers, and pane key choreography.
// shuttleengine and the run loop it drives know only the Engine interface,
// so a second provider engine would be added alongside this package without touching either.
//
// Claude's trust-this-folder gate is a selection list, not a confirmation prompt;
// the caret does not start on the accepting option.
// Confirming the selection as it stands quits claude, so every agent spawned in an unaccepted directory dies at startup.
// That includes every freshly created fabric worktree pair.
// TrustDismissSequence reads the caret out of the capture it is given rather than assuming a position,
// and it presses nothing when it cannot find the accepting option.
//
// The mirror hazard is equally silent.
// Once a run is under way a capture is the agent's own transcript,
// and every phrase that identifies a gate is ordinary English an agent writes.
// A gate is therefore never classified from a phrase alone.
// Startup requires positive evidence that a dialog is rendered:
// an accepting-option line adjacent to the last caret, or claude's own "Enter to confirm" footer just below it.
// The classifier locates the option line with the helper TrustDismissSequence uses,
// so it never names a gate the dismissal would then have to walk blind.
//
// Claude Code's first-run screens, the onboarding theme picker and the login method picker, classify as StartupSetup.
// Their heading counts only below the last input-box rule, so transcript prose that quotes one never does.
// No key a run sends answers such a screen; SetupWayForward names `lym claude login` for the run's account.
//
// A Stop line whose turn ended with background work still running becomes EventWaiting,
// and its Event.Outstanding lists that work as provider-neutral shuttleengine.BackgroundTask values.
// The Stop payload's background_tasks list is authoritative when present, even empty;
// the transcript fallback runs only when the key is absent or not a list.
// A payload that hides a running task counts as no outstanding work.
// The outstanding-fork reading (OutstandingForkReader) reads the session's own transcript, narrowed to forks.
// Claude Code writes a queue-operation line the moment a notification arrives during a tool call,
// so the reading turns empty while a session that waits on its forks is still inside the waiting call.
//
// Every Bash command an agent runs gets `/dev/null` as its default stdin through Claude Code's `CLAUDE_ENV_FILE`.
// Prepare writes `bash-env.sh` beside settings.json,
// and both the launch and the resume line lead with `CLAUDE_ENV_FILE` naming its absolute path,
// so an interpreter left reading the tool's open stdin ends at once instead of hanging the session.
// The file also prepends the parent directory of `agentname.LymBinEnv` to `PATH`,
// so the Bash tool shadows the executables the pane shell shadows;
// a resumed session follows its pane's latest binary.
// In a session with the git shim it then prepends the shim directory `tenting.GitShimDirEnv` names,
// so the shim stays ahead of that directory.
// It changes only the default stdin and `PATH` of the tool's own shell and grants or denies nothing.
// A `CLAUDE_ENV_FILE` the operator's own environment exports is overridden for lym-spawned sessions only.
//
// The engine owns a layered config module, `claude.yaml`, declared in config.go.
// The Claude accounts are the machine's, registered once for every hub in one machine-wide registry.
// The registry sits under the per-user lym state directory, in the directory lymdirs.ClaudeRegistryDirName names.
// It is written under its lock through internal/state.
// A machine with no registry record seeds it once from the `~/.claude-account<n>` directories present.
// The seed skips one that resolves to `~/.claude`.
// A record that holds no number is present and seeds nothing.
// RegisterAccount adds a number and refuses one whose directory resolves to `~/.claude` or exists and is no directory.
// When the directory is absent it creates it.
// It links `settings.json`, `plugins` and `CLAUDE.md` through internal/fslink.
// It does so in a new directory and an existing one alike.
// Each link is made only when `~/.claude` holds the entry and the directory lacks it.
// On Windows a file cannot be linked, so it refuses while the directory lacks a shared file `~/.claude` holds;
// copying that file into the directory by hand and registering again passes.
// A launch on a numbered account names a link for each shared entry `~/.claude` holds.
// shuttle guards those links around a tent.
// So a file or directory of the account's own in such a link's place refuses a start inside tenter.
// Each names that account's register verb as the way to make it again.
// UnregisterAccount removes a number and leaves its directory and login untouched.
// RegisteredAccounts lists the numbers with their directories and whether each holds a login.
// OperatorLaunch builds the operator's own session on a registered number, exporting its directory.
// Account `<n>` is the login in `~/.claude-account<n>`, derived from the number and never configured.
// A hub names its accounts by letter, since numbers differ per machine and its board is shared.
// `claude.account_letters`, set in the hub's default layer and refused in a hub worktree's own file, lists them.
// `claude.account_numbers`, a machine key, maps a letter to this machine's number.
// A letter it leaves out maps to its position, `A` to 1.
// While the hub sets no list no letter is refused as unlisted,
// and the hub's letters are every letter whose number the registry holds.
// RegisteredAccounts gives each number the hub letters that map to it.
// ResolveAccount resolves a setting value to its letter and number.
// HubLetters returns the hub's letters.
// The keys `claude.registered_accounts`, `claude.accounts` and `claude.account_pins` are retired.
// The machine layer still admits them, and they read as absent.
// LoadConfig warns of them once per process for each file and key set, naming one `--unset` per key the file holds.
// A launch and every account verb first migrate a machine file that holds the retired list.
// Each listed `~/.claude-account<n>` of positive weight registers n in the registry.
// An entry that resolves to `~/.claude` registers nothing.
// No usage record is seeded.
// The retired list is then removed, and the pins with it when the file held them.
// A list naming no such directory stays, and so does its warning.
// A local override may set every key but `claude.binary` and the tool denies.
// The engine is told its directories and derives none.
// Prepare, OpenLaunch, PromptCacheLifetime and KeepWarmCaps each load claude.yaml through them before anything else,
// so an invalid file refuses a run start, a resume and an open, naming the file, the key and `lym config claude`.
// No other method and neither constructor loads it;
// an engine built by New, with zero directories, refuses those methods.
// NewFromConfig keeps the zero Worktree, which means no worktree is told.
//
// The told worktree's account directory holds the account file `accounts.json`.
// The usage records `usage/<n>.json`, one per account number, are the machine's, in the registry's directory:
// every hub reads them, and the status line and the usage-limit switch of every hub write them.
// An account whose machine-wide record holds no reading takes the newest per-hub reading by its read time.
// It does so once, on its first read.
// It looks in the `usage/<n>.json` an older build kept in the account directory of each hub.
// Those hubs are the ones the machine's hub record names.
// After that the per-hub readings stay unread, but a per-hub block still counts:
// an account's block reads as the latest of the machine-wide one and every such hub's.
// A row or a usage record that names the legacy value `default` reads as none.
// Both are caches a fresh machine starts without:
// a missing, empty or undecodable file reads as the zero record.
// Each is rewritten under its own lock with the keys it does not declare kept.
// A writer of the account file reads the session ledger while it holds the account file's lock,
// so no holder of the ledger's lock takes the account file's:
// the two locks are taken in that one order on every hub of the machine, and no two of them wait on each other.
// The account file holds one row per worktree under its `rows` key.
// A row holds the account setting, `auto` or a letter.
// It also holds the pick record, the letter and account number the worktree runs under.
// For `auto` they are the ones a pick took.
// A task worktree's row may carry the pin marker, which SetAccount alone writes for a letter and clears for `auto`.
// A pinned row's setting wins over the worktree's setting up the hub; a row without it is read only for display.
// A row an older build wrote, naming the legacy `default`, a number as its setting or no letter, reads as none.
// The older `worktrees` map stays in the file unread, so an older build still decodes it.
// The engine never reads the board.
// shuttleengine.Worktree.Account tells it the worktree's account setting and the place that set it.
// That setting is given the task worktree's pin, which the hub's lookup returns over every place.
// A setting of the legacy `default` reads as `auto`.
// A number from 1 to 26 reads as the letter at that position, which counts as listed.
// A number above 26 is refused, and so is a letter written as a letter that a set list lacks.
// A worktree's setting is `auto`, which lets the engine pick, or a letter.
// A letter names the account its number maps to on this machine, which must be registered and hold a login.
// A launch, a resume that resolves its account afresh, SetAccount and the usage-limit switch write a row or run a pick.
// ReserveAccount runs a pick and records it in the session ledger, and writes no row.
// No other call does: a transcript read only reads the row, and reads a worktree with none under `~/.claude`.
// Every fresh session resolves its setting at its launch, a pinned task row through its pin, and writes the row.
// `auto` never keeps the row's account: each fresh session picks anew among the accounts the hub's letters map to,
// and a fixed letter follows the machine's map.
// A letter whose number the machine does not register refuses the launch.
// For a task worktree the refusal names `lym claude account set <letter>`, `lym board upsert` and `beam.task_account`.
// For the prime or a beam it names `beam.account`.
// It also names `lym claude account register`, `lym claude login` and `claude.account_numbers`.
// A number whose directory holds no login refuses the launch naming the directory, and `auto` with no candidate refuses;
// no path falls back to `~/.claude` or to another number.
// TentEnv, LaunchedTentAccount and NextTentAccount implement shuttleengine.TentAccountReader.
// A start inside tenter runs with Claude Code's nonessential traffic off.
// It runs on the account's confined config directory, `claude-tent/<n>` under the per-user lym state directory.
// The default account's is `claude-tent/default`.
// It never runs on the account's own directory, which keeps the real login.
// The directory is made ready before each start made outside a tent,
// and a start resolved inside one leaves it as the outer start made it.
// It gets a link to each entry `~/.claude` shares with every account, and a copy of the account's `.claude.json`.
// The copy is taken only when the directory holds none.
// It also gets the directory Claude Code writes its rm wrapper into, with any link or file there replaced.
// It also gets a stand-in `.credentials.json` written from the real login.
// The stand-in keeps the real login's OAuth fields but its tokens, which read `stand-in`, and expires a year ahead.
// Claude Code so never refreshes it; the policy's trusted route sets the real token on each request.
// A spec or open spec marked Confined launches on that directory.
// Its `account.json` records that directory beside the account's own one.
// The login renewal, the login file and the guarded credentials read the account's own directory.
// It runs on the account a launch record names, or the one a fresh launch takes now.
// Asking for the latter judges the stored usage readings and takes none.
// It refuses an account number the machine does not register.
// CheckAccount, ReserveAccount, HeldAccount and DropAccount implement shuttleengine.AccountKeeper.
// SwitchAccount implements shuttleengine.AccountSwitcher.
// CheckAccount refuses a new or taken-over worktree whose setting resolves to no account this machine can run on.
// It writes nothing: no row and no pick.
// HeldAccount reads a worktree's row and the hub letters that map to its account number now.
// DropAccount removes the row of a worktree that goes.
// A pick takes the first logged-in candidate of one order over the registered accounts the hub's letters map to.
// The order is judged on account numbers, never letters, against `claude.pacing`, whose every key is a machine key.
// An account admits one more session of a kind and model when no usage limit blocks it.
// With pacing on, its five-hour window must also forecast at most the five-hour target with the session added.
// An account whose plan lacks that window is not held to this.
// The target sits close to the limit.
// The seven-day horizon forecast refuses no session, but with pacing on a seven-day window already at its limit does,
// and a launch whose expected time is known is held to the seven-day limit to its end.
// A window's forecast is its use plus its burn times the hours to its reset, capped at the horizon.
// The horizon is an hour by default, so a fresh five-hour window admits sessions as fast as its limit allows,
// and the forecast reaches the reset only in the window's last hour.
// The burn is the summed rate of the account's active launches and its open reservations, with the session's own.
// A rate is measured from the account's sample log over the rate span.
// It is per kind and model, else per kind, else per account.
// A pair of samples counts only when both hold an active launch and the window under one reset;
// its rise is shared among the later sample's launches, and each adds the pair's span to its active time.
// A key under the minimum active time, or whose launches saw no rise, gives no rate of its own.
// The account's own rate needs only the minimum active time, and its rise under one point counts as one.
// A key with the minimum active time and no rise caps the rate taken in its place at one point over its own active time.
// An account with no rate admits sessions up to the fallback cap.
// The cap holds only while its five-hour reading is used to at least the fallback threshold.
// Below that threshold, or once the reading has reset since it was taken, the forecast alone bounds the account.
// The window then has room for sessions whose rate is not measured yet.
// The cap's refusal names each session it counts by its kind and its hub.
// It also names a reservation's worktree, and it keeps running and reserved sessions apart.
// A window whose reading has reset reads fresh,
// and a window missing from an account's record of other windows never binds.
// A reading that lacks a window drops the stored one once its reset has passed,
// so an account whose plan drops a window stops showing the old figure.
// A judgment of the accounts takes a usage reading itself of each account whose reading is stale.
// The question of the account a start inside tenter would take takes none.
// A reading is stale when none of its windows was read in the last ten minutes and no such reading was tried in them.
// A running session's status line reads its account each minute, so only an account with no session goes stale.
// The reading comes from Claude's account usage endpoint, with the access token of the account's own login.
// The token is read from the credentials file in the account's config directory, so a darwin keychain login gives none.
// The usage reading never renews a token past its expiry.
// A renewal there would rotate the login under the sessions that hold it.
// The endpoint is a Claude Code internal.
// A refused request, an unreachable endpoint or an undecodable answer is logged.
// The stored reading then stands.
// A reservation takes its readings before it holds the session ledger's lock.
// The candidates rank: a blocked account after every other, by its block's end;
// then an admitting one first, then the higher weighted total of the named factors, then the lower number.
// With pacing on, a refusing account whose seven-day window is at its limit comes after the other refusing ones.
// With pacing on, an account the row of the prime or a beam runs on is kept for the hub's orchs.
// Once its seven-day window is used past its orch limit, a task session passes it over.
// The limit is 100 less the room the orch sessions on it are forecast to need until the seven-day reset.
// It is never under `claude.pacing.orch_reserve`, which alone decides while no orch rate is measured.
// The orchs' rate is their share of the seven-day rise per hour of wall time over the sample log's current period.
// As the reset nears, the reserve shrinks.
// That holds for a task's pick, reservation and usage-limit switch while another logged-in account admits the session.
// With no such account the task session takes it.
// An orch's own session is never held by the reserve.
// `weekly_spend` scores the weekly headroom the five-hour windows can reach before the weekly reset.
// It divides by the hours to that reset, so an earlier reset ranks first and headroom past reach counts as lost.
// It scores as a multiple of the whole quota spread evenly over the week.
// `window_room` scores the five-hour target less the five-hour forecast with the session, as a share of the target.
// It divides by the horizon as a share of the pacing horizon, taken as at most five hours.
// So an unused window whose reset lies past that horizon scores 1.
// A five-hour window the plan lacks never binds, so it scores as an unused one.
// Both factors score about 1 at their even reference, so equal weights give the weekly spend a like share of the pick.
// With pacing off every unblocked account admits and the least room left ranks last.
// Each pick appends a record to the session ledger: its time, kind and model,
// and each candidate's factors with their inputs, scores and weights, its total, its admission and whether it was chosen.
// AdmitAccount and AccountOrder give the same judgment outside the engine.
// ReserveLaunchRoom holds a fresh launch in a task worktree on `auto` until an account admits its session.
// When the launch's expected session time is known, an account also needs room for the session to its end:
// each window is forecast to the earlier of that end and its reset, with the session's rate added,
// and the five-hour window may reach at most the five-hour target, the seven-day window at most its limit.
// A window is left out of that check when the session alone would take it past its bound.
// That is judged over the shorter of its expected time and the window's length, since no account could have that room.
// An account that admits by its forecast but has no such room ranks among the refusing ones.
// The admitting account is then reserved for the launch to take.
// A worktree holding a reservation no launch took is admitted at once while the launch's expected time is unknown.
// Such a reservation is the one made for its run's start.
// With a known time the reservation is judged afresh, a refusal keeps it and an admission replaces it.
// While no account admits, the session ledger keeps the launch's wait.
// AccountOverview lists the waits of the hub whose launch asked in the last three minutes.
// ShowAccounts names each registered account's admission, each window's forecast and its active launches per kind,
// and the account a fresh `auto` session would take, with the reason.
// It names the orch reserve on each account the hub's orchs run on.
// An account's blocked-until time is the end of its current refusal, never a block that has passed.
// It names the number each hub letter maps to, and marks an account no hub letter maps to as one the hub does not run on.
// ExplainPicks gives the recorded picks newest first.
// SwitchAccount records a usage limit against the account the run launched under, whatever that account.
// It reads that account from the run directory's `account.json`;
// a recorded account that is neither a number nor an older build's `default` counts as none and blocks nothing.
// It moves a run only when the worktree's setting resolves to `auto`.
// The setting is read under the pin of its row, not by the row's value.
// The run goes to the first other unblocked logged-in account of the order that the hub's letters map to.
// The run directory's record is rewritten to that account, so a resume of the run stays on it,
// and the row takes `auto` as its value and the pick's letter and number.
// A letter, a setting that does not resolve and an `auto` run with no candidate report false, so the run waits.
// RenewLaunchedAccount moves a run's `account.json` onto the account the worktree's setting resolves to now,
// so a resume of the run carries the transcript there.
// Unless told always, it moves only a run whose launched account fails the setting:
// under a letter, an account other than the letter's number;
// under `auto`, an account the hub's letters do not map to, or one with no login or under a usage limit's block.
// Checking usability rather than the pick keeps an `auto` run in place when the pick's order shifts.
// A run that recorded no number, `default` among such records, always fails the check.
// Only a run that moves records an auto pick, and its renewal can put the record and the row back.
// A StopFailure whose error is `authentication_failed` marks its turn end AuthFailed.
// RenewLogin then renews the login of the run's `account.json` account.
// It serves a tented session, which cannot store a renewed login.
// It runs `claude auth status` on the account's config directory, and only when this process runs outside every tent.
// Claude Code so stays the only program that renews a token.
// The login counts as renewed when the credentials file then holds a token that is not expired;
// one already unexpired counts without the command, unless the session failed its login again since its restart.
// After such a repeat failure, an unexpired token other than the one the restart resumed on counts without the command.
// The command's own output is never read.
// Each launch records in the run directory the digest of the real token the session runs on.
// RenewDueLogins runs that command, outside every tent, on one account per call.
// It picks the hub's account whose access token expires first before the time it is given.
// An account whose renewal keeps failing is left alone for a back-off that doubles up to an hour.
// Every renewal of one config directory holds that directory's lock and reads the credentials file again under it.
// Two renewals so never spend one refresh token.
// It leaves alone a login whose refreshTokenExpiresAt has passed, which only the operator's new login renews.
// A tented session's waiting process inside a tent then finds the renewed token and resumes on it.
// SetAccount, ShowAccounts and RecordStatusLine are the verbs of `lym claude`.
// AccountOverview gives a view outside the engine each of the hub's registered accounts by letters and number.
// Those are every registered account, except while the hub sets `claude.account_letters`.
// They are then only the accounts its letters map to.
// Each shows its block, and each window's use, reset, reading time, staleness, absence and forecast.
// Each also shows when its login runs out, read from `claudeAiOauth.refreshTokenExpiresAt` in its credentials file,
// and the `lym claude login` step that logs it in again; ShowAccounts names the same.
// A credentials file that does not read or lacks the field shows that end as not known, never as passed.
// It also gives the account a fresh `auto` session would take, with the reason.
// It warns of no registration and of a retired key.
// It also warns of a `claude.account_letters` list that maps to no registered account.
// A status line reading stamps each window with the time it was read.
// SetAccount pins or unpins a task worktree's row and refuses the prime and a beam.
// RecordStatusLine never writes or clears the blocked-until time.
// Every launch the engine builds resolves the told worktree's account first.
// A launch whose config does not load is refused; a bad account list never degrades to none.
// Every launch runs on a registered numbered account, exported as `CLAUDE_CONFIG_DIR`.
// The exported path is the account's `~/.claude-account<n>` expanded.
// The export is outermost on the launch and resume lines.
// A number whose directory resolves to `~/.claude` unsets the variable instead.
// Setting it there moves `.claude.json`.
// Either way an env module's `CLAUDE_CONFIG_DIR` never reaches a Claude launch.
// An engine told no worktree launches on `auto` over every registered account.
// With none holding a login it refuses, naming `lym claude account register` and `lym claude login`.
// A strand relaunched from its stored line keeps the account it launched under.
// A resume stays on the account the record in the run directory of its session names, when it is a registered number.
// A record on the legacy `default`, or on a number the registry no longer holds, resolves afresh as a launch would.
// The resume's transcript read then writes that account to the run directory, and carries the transcript there.
// A resume no record decides picks as for a session of no known kind at the launch.
// The transcript read of an engine told a hub board directory picks the same way.
// The session's kind therefore never parts the two.
// Every session gets the lym status line, which replaces the operator's own.
// That includes the operator's own `lym claude` sessions.
// Its command names the launched number and the flags `--kind`, `--model`, `--launch` and `--activity`.
// `--kind` is the session's kind and `--model` the model key the launch resolved.
// `--launch` is the launch's id: the taken reservation's id when the launch took one, and otherwise the session id.
// `--activity` is a run's activity stamp, which every tool call, a fork's included, and every compaction touch.
// The kind is a run's row name, `orch`, `operator` for the operator's own session, or the role name.
// Its refreshInterval is the sample spacing, a minute, since the event-driven runs can go quiet while forks work.
// The command first reads the launch's cached status line, `statusline/<launch>` in the machine-wide directory.
// While that line stands it prints it through shell builtins and starts no process but `date`;
// once the line falls due, or with no cache, it runs lym.
// The cache holds the Unix second the line falls due, then the line.
// A call naming its launch rewrites it to stand half the sample spacing,
// so the timed run of a quiet session always finds it due and samples the account.
// A launch's cache is removed when its ledger entry is pruned,
// and each ledger stamp removes any cache file older than the pruning age.
// It records the usage reading under the launched number in the machine-wide record;
// a reading on the `default` a session an older build launched names is shown and not recorded.
// A call naming its launch also stamps the launch in the machine-wide session ledger `ledger.json`.
// The entry holds its account, hub, kind, model, last activity and the time of its newest call.
// Neither time moves back.
// The last activity is the activity stamp's modification time.
// For a launch with no stamp it is the newest write of the session's transcript and its subagents' transcripts.
// With a reading the call then appends a sample to the account's log `samples/<n>.json`.
// A sample holds the time and each window's percentage and reset.
// It also holds the kind and model of each launch on the account active within ten minutes.
// A sample is appended only when a window changed or a minute has passed since the last one.
// Ledger entries, pick records and samples older than a day are pruned on write,
// so a rate span longer than a day is refused at load.
// The ledger also holds reservations under their launch id,
// so the account's burn counts a session before its status line first runs.
// ReserveAccount admits a run's first session under one hold of the ledger's lock and writes the reservation there.
// It judges the candidates its worktree's setting resolves to, and a refusal writes nothing.
// A reservation names the hub and the worktree it is for.
// A new one replaces the worktree's earlier one that no launch took.
// The worktree's next fresh launch takes it: the reservation is marked taken and renewed,
// and the launch runs on its account while the setting is `auto` and the account is logged in and not blocked.
// A launch that settles on another account releases it.
// The first stamp of the launch that carries activity drops its reservation.
// A reservation never dropped lapses a short span after it was made or last renewed, and a lapsed one is never taken.
// The sample log is written only under the ledger's lock.
// A call naming no launch, from a session an older build launched, records the reading alone.
// It shows `<account>: [5h: <n>%] [7d: <n>%]`, `<account>` being `default` or the number as the board names it.
// That is the hub letters that map to it with the number, such as `Account A [1]`, or `Account [1]` outside every hub.
// ScrubbedEnv names `CLAUDE_CONFIG_DIR`,
// so a server spawned from a pane on one account never hands it to a pane with no export.
//
// The launch and resume lines both carry `CLAUDE_CODE_PROMPT_CACHE_TTL`,
// so a main conversation writes its prompt cache at the TTL its role needs, not at Claude Code's subscription default.
// Prepare and OpenLaunch resolve it from the spec's role through `claude.prompt_cache_ttl_roles`.
// A role missing there takes `claude.prompt_cache_ttl`.
// They refuse a configured value that is not `5m` or `1h` before any artifact is written.
// The value is fixed for the session's life, since a resume line is never rebuilt.
// The `env` block of the settings file each launch writes sets both TTL variables to the same TTL.
// Claude Code applies a settings file's `env` over the process environment.
// It ranks the file passed with `--settings` above the user settings,
// so a user settings file that sets either variable does not override the role's TTL.
// `claude.keep_warm_cap` and `claude.keep_warm_cap_roles` set the longest single wait an agent of a role blocks on.
// A configured cap is at least 60 seconds.
// Only a test build of lym lowers that floor, by stamping `KeepWarmFloorStamp` through the linker,
// so a test of the built binary waits out a short cap while the floor stays closed to configuration.
// Both lines also carry `BASH_MAX_TIMEOUT_MS` at one hour, so no Bash call stays in the foreground past that ceiling.
// The launch, resume and open lines carry `CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL` at the main conversation's TTL.
// A request that asks for one hour does not read a cache entry written at five minutes,
// so a fork on a longer TTL than its parent would write the parent's whole context again.
// Claude Code moves a subagent's foreground Bash call to the background after 180 seconds.
// Only a subagent whose prompt cache is one hour is exempt.
// A session on a shorter TTL is therefore told in its appended prompt to keep gate calls out of its subagents and forks.
// An opened session in a hub with no board carries no appended prompt and gets no such passage.
// A role on one hour keeps forks whose gate calls stay in the foreground for the whole keep-warm cap.
//
// The context reading comes from the transcript a Stop payload names:
// the latest main-chain assistant usage entry or compaction boundary.
// Every failure degrades to an unknown reading.
//
// The session-usage reading (UsageReader) sums a finished session's tokens, forks included and also broken out.
// A message counts once however many transcript lines carry it.
// An unreadable transcript makes the whole reading unknown, and a missing `subagents/` directory is zero forks.
//
// The transcript reader (TranscriptReader) locates and reads finished sessions with no run.
// A worktree's project directory is `projects/<dir>` under every known config directory;
// `<dir>` is the worktree path with every non-alphanumeric byte as a hyphen.
// The known directories are each registered account's directory and each retired account's,
// and the confined config directory of each registered account and of the default account.
// They include the `config_dir` that each kept run directory's `account.json` records.
// That finds a session launched on a named account's directory after the retired list is unset.
// They also include the env module's `CLAUDE_CONFIG_DIR` and `~/.claude`.
// A session id found in several directories is one session, its most recently written copy.
// A missing projects root, project directory or `subagents/` directory yields none of them and no error.
// A malformed or half-written line is skipped;
// a vanished transcript fails the read, naming its path.
// A subagent transcript reads as a fresh subagent's only when the `.meta.json` beside it names a non-fork type.
// Any other reads as a fork's, as does one whose `.meta.json` flags a fork.
//
// The message pricer (MessagePricer) prices one message's neutral usage from its model.
//
// The session-signal parse (SessionSignalParser) is in signals.go.
// It reads the same events file as ParseEvents but yields a separate stream of provider-neutral signals.
// The stream holds one signal per hook line.
// A recording hook writes a stamp line `{"lym_stamp":"<hook>","lym_at":"<RFC 3339 UTC>"}` before its payload,
// and the parser gives a payload the time of the nearest preceding untaken stamp naming its hook;
// a payload with no usable stamp reads a zero time.
// The count the parser reports as consumed stops before the trailing run of stamp lines with no payload after them,
// so an incremental reader sees each stamp with its payload at its next read.
// A transcript-fallback turn end's tasks are read from the transcript at parse time,
// so the same line parsed again later can read fewer.
//
// The events file holds a stamp line and then the hook's payload line for each recording hook.
// The hook command is plain POSIX `sh`, `date`, `cat` and `printf`.
// A failed stamp never blocks the payload append, and every hook but Stop exits 0 whatever the append does.
// No recording hook prints to standard output,
// so the `PermissionRequest` recording answers no request and leaves Claude's own dialog to decide it.
// The one exception is the `compact` `SessionStart` entry's second command, which Spec.ContextAfterCompaction sets.
// Hooks that fire at once can interleave their stamps ahead of both payloads, which the pairing by hook name absorbs.
//
// Every run's PostToolUse, PreCompact and PostCompact hooks touch shuttleengine.ActivityStampFileName.
// The file sits beside the events file.
// A tool call, a fork's included, and a compaction move the run's activity stamp without growing the events file.
// No SubagentStart or SubagentStop hook is installed:
// an unmatched start would read a crashed fork active without bound.
// The settings leave Claude Code's `autoContinueAtUsageLimit` unset,
// so a session the usage limit stopped waits for the orch's wake and revive rather than racing it.
// They hold only what differs per session or role.
// What every session of a worktree shares comes from the worktree's `.claude/settings.local.json`.
// That file includes the empty `attribution` and `promptSuggestionEnabled` false, which IdleSession needs.
// heddle renders that file at the session's anchor, and a session started where none is rendered goes without them.
//
// An engine told a hub board directory also installs creel's mail hook as a second PostToolUse entry,
// and merges creel's delivery into the Stop recording; a standalone run installs the plain recording alone.
// HookOutput hands the strand's mail to the session as additional context.
// It also shows the mail to the operator as the system message.
// No output carries `decision` or `reason`:
// a blocking hook would reach the model twice and the operator once, while additional context reaches it once.
// RewakeOutput returns the text plus a newline and exit code 2, the `asyncRewake` wake.
// Claude Code runs an event's matching hooks in parallel,
// so a separate creel Stop hook could not keep the recording from logging a turn end its mail then continues.
// The merged Stop command therefore records only when no mail was handed out,
// and an exit other than 0 records the turn end.
// The idle waiter runs as a second Stop entry with `asyncRewake`, waking the idle session when it exits 2.
// Prepare marks the launch CreelHooks exactly when it passes the board directory's flag directory.
// A spec's turn hook command (Spec.TurnHookCommand) joins the UserPromptSubmit and Stop commands.
// It runs with its output discarded, and in the merged Stop command it runs before creel's delivery.
// Bound: a merged command killed at its timeout after the write never reaches its record step,
// so the turn ends with no Stop record when Claude Code drops the killed hook's output.
//
// The edit hook (EditRecorder) is a PostToolUse entry matching `Edit|Write`.
// It is carried for a run that is not interactive while `shuttle.edit_loop_edits` is above 0.
// RecordEdit appends to shuttleengine.EditRecordsFileName, never to the events file.
// Each record carries the file's content hash.
// With it, shuttle's edit-loop watch can tell an edit that returns the file to earlier content.
//
// The web hook (WebLookupParser) is a PreToolUse entry matching `WebSearch|WebFetch`.
// Every run's settings document carries it, and so does every opened session's in a hub.
// It runs `lym shuttle hook-web claude` with `async`, so the call never waits on it and it can never deny the call.
// WebLookup reads the call's query or URL and the session id, for a line in the hub's web log.
//
// The batching nudge (BatchingNudger) is a PostToolUse hook.
// It adds one line to the calling chain's context when the chain's recent calls break lym's batching rules;
// it never denies a call.
// `claude.batching_nudge` block holds `claude.batching_nudge.enabled`, the breach switches and the thresholds.
// ValidateBatchingNudge refuses invalid thresholds while the hook is on.
// Prepare copies the block into `batching-nudge.json` beside the events file,
// so a running session keeps the values its Prepare wrote.
// Claude Code writes a message's lines to the transcript only after its calls start,
// so the judgment rereads the tail until a message holds the call, and a call still missing is left silent.
// A call carrying an agent id reads and counts against that agent's own sidechain transcript.
// Bound: the hook is a heuristic, since some lookups must run in sequence, so it fires at times on a right call.
//
// The activity reading (ActivityReader) takes the session's last activity, its forks included.
// A fork with a tool call that has no result, last written within `bashMaxTimeout`, reads as active now.
// A held foreground call writes nothing, so a Master waiting on a working fork would otherwise read quiet.
// It also reports an API error: the newest main-chain assistant entry that carries `isApiErrorMessage`.
// A sidechain entry never counts, and a later normal turn end clears the error.
// The usage limit carries the reset time the entry's text states, if it has a readable `resets 2pm (Europe/Oslo)` clause.
// The classification alone decides that the limit stopped the turn.
// Every failure degrades to the zero reading.
//
// The usage-limit reading (UsageLimitReader) reads Claude Code's own classification,
// the `error` field `rate_limit` on a synthetic `isApiErrorMessage` entry,
// and never the entry's text or the agent's words.
// A turn end is usage-limited when the main chain's newest turn end is such an entry.
// It is also usage-limited when a fork's newest assistant entry is one written after the main chain's previous turn end.
// Every failure reads as no limit.
//
// CarryTranscript runs ahead of the resume check, and both are told the run directory of the session they resume.
// It copies the session's newest transcript into the account directory the run directory's record names.
// When the record names no registered account, it copies into the directory of the account resolved afresh.
// A resume inside tenter copies into that account's confined config directory, and its check reads that directory.
// The source stays in place, so a resume finds its transcript after the run's account changed.
// The resume check refuses a session whose registry entry names a live pid, with a `shuttleengine.SessionHeldError`.
// The refusal is lifted when the process's start time differs from the entry's `procStart`.
// That difference proves the pid was reused.
// A session with no transcript in the resolved directory's project for the pane cwd is refused.
// The refusal wraps `shuttleengine.ErrNoTranscript`.
// SessionHolder names the live pid holding a session by the same rule.
// When an entry's `pidDomain` names another PID namespace, both look for the process with that pid in that namespace.
// They name it by the reader's own pid for it.
// A leftover entry of a confined session that ended, and that records a `procStart`, blocks no resume.
// It matches no process, or one in a later namespace of the same number, whose start time differs from `procStart`.
// Bound: a reader sees only the processes of its own PID namespace and those below it.
// From inside a confinement, a live session registered elsewhere so reads as held by no process.
//
// The session prober (SessionProber) reads process liveness from the registries of every known config directory.
// It treats the registries as one set.
// A session is alive when an entry names it and the live pid's start time equals `procStart`.
// It is dead only for an entry whose pid is gone and no registry or entry is unreadable;
// every other case, including a session Claude Code exited normally, reads unproven.
// An entry whose `pidDomain` names another PID namespace proves neither.
// The prober does not look for its process in that namespace.
// A confined session read from outside its confinement so keeps the state its turns give.
// The prober also reads the interrupt marker, the user's `[Request interrupted by user` entry.
// The marker is read from the transcript a turn start's `transcript_path` names.
// It counts only as the newest main-chain entry; a missing path or unreadable transcript reads as no interrupt.
// A turn's progress (TurnProgressReader) is read from the newest main-chain user or assistant entry:
// in flight, over or unknown, with every missing or ambiguous case reading unknown.
//
// The engine takes text as one bracketed paste (TextPaster).
// `PasteSubmits` is true on the assumption that an Enter right after a bracketed paste's end submits it in Claude Code;
// a live check pins it, and if it fails the one constant flips and shuttle sends the first Enter itself.
// No key sequence opens with an Escape, which could complete a double-Esc or interrupt a turn.
// InterruptSettle is 2 seconds, on the assumption that Claude Code's double-Esc window is shorter.
// ClearInputSequence is one `C-u`, which empties a one-line draft without interrupting a running turn.
// RestoredPromptClearSequence clears the prompt an interrupt restored into the box.
// It sends one `C-u` per box line with a `BSpace` between each pair, since `C-u` deletes only the caret's row.
// OwnPastePlaceholder recognises the `[Pasted text #<n>]` form Claude Code collapses a pasted draft into.
// PlainBoxCapture blanks a box whose every cell but a lone unstyled `%` is drawn faint.
// That is how Claude draws its placeholder and prompt suggestion.
// Anything else reads as a draft, so the reading fails closed.
// IdleSession, StrayInput and RunningTurn share one running-turn reading:
// the "esc to interrupt" hint matched over the whole capture.
// QueuedInput reads a queued command from the "Queued · ctrl+x ctrl+s to send now" line under its message.
// RewindPicker and DismissiblePicker read a picker as shown only when its phrases are on screen and no input box is,
// so a transcript quoting a picker's text above a live box is not a picker.
//
// A spec that names skills carries the skill-load message on the launch line, so the session's first turn is the load;
// the prompt pointer comes back as Launch.PromptLine for shuttle to send after the skills.
// ClassifySkillLoad checks that turn from the transcript a Stop payload names.
// It degrades to an unverified report whenever the transcript cannot settle it.
//
// The engine announces each standing tool deny to the session and tells it to trust and answer creel mail.
// It does so through the run directory's append-system-prompt.txt, which the launch and the resume line both name.
// The file holds the deny notice and the creel trust sentence.
// It also holds the subagent passage, which names the effort and skills from the shuttle config's agents.yaml.
// Whether or not agents.yaml names an effort, the passage has each fresh subagent's brief forbid `cd`.
// On a prompt-cache TTL under an hour the passage also keeps gate calls out of subagents and forks.
// Finally, it holds the standing passages heddle's layers hold for the claude engine.
// The text goes in a file because its sentence holds a double quote.
// An argument passed through pwsh's Legacy mode (an npm claude.cmd shim) would drop that quote.
// A resume reuses the file its launch wrote; a Prepare that runs again reads the passages afresh.
// The settings set `CLAUDE_CODE_SUBAGENT_EFFORT` to the role's effort on a model the efforts table does not name.
// A spec that names a remote-control session adds `--remote-control` with that name to the launch and resume lines.
// A session's remote control reads as connected once its transcript holds a `bridge-session` record.
// Claude Code writes that record when the connection is made.
// A connection Claude Code refuses, such as one an organization's policy disables, writes none.
//
// Both the deny hooks and the notice are built from one deny list in settings.go, so the two cannot drift.
// The Claude rows come first; the Bash denies render the rows of `internal/shellguard`'s table as PreToolUse(Bash) hooks,
// and that package documents what each row matches, lets through and falsely denies.
// The one Agent row denies a call that sets `isolation: "worktree"`, in every run,
// so a subagent works in its session's worktree and Claude Code makes no git worktree inside it.
// Beyond the agent types the session scope denies, every other Agent call runs:
// a subagent or fork runs inside the session and shows in its own pane.
// Every row is a guardrail over static text and not a barrier.
// The python row is installed in every run, and its hook asks `shuttle hook-python-allowed` on each matching call,
// so a change of `shuttle.deny_python` reaches running sessions with no restart;
// a lym that is missing or fails keeps the deny.
// The publish row is installed only for a run whose spec sets `DenyPublish`.
// The read-only rows are installed only for a run whose spec sets `ReadOnly`.
// Such a run also carries one PreToolUse hook on Edit, Write, MultiEdit and NotebookEdit.
// The hook refuses a call whose `file_path` or `notebook_path` is not one of the spec's output files,
// and the deny notice announces it.
// Prepare adds it to the finished settings document, since it is rendered over the run's own files.
// The manifest lists it as the guard `read-only-edit-deny`, keyed to this engine and never compared.
// The tmux and script row is installed in every run whose spec does not set `AllowRawTmux`, interactive runs included.
// The refuse-raw row denies a Bash command starting with a prefix the hub lists in `gate.refuse_raw`,
// so every test run in an agent session goes through `lym gate test`.
// Prepare reads `gate.refuse_raw` and the row `gate.scoper` names over the engine's dirs.
// It reads them through `gateslot.LoadLaunchGuards`.
// It fills `shuttleengine.Config.RefuseRaw` and `shuttleengine.Config.Language` on its copy of the config.
// It renders `standingDeniesFor` over that list, the stray root, the shipped language table and the language row.
// A language row that lists source extensions adds the foreign-script row.
// That row is installed and announced in every run that is not interactive.
// The lym directory row is installed in every run whose config names a worktree root that is not its anchor.
// An absent file leaves the list empty and renders no row.
// A failure in a key the launch does not read is logged as a warning and the launch goes on.
// A file that does not merge refuses the spawn with the loader's way forward before an artifact is written.
// So does an invalid `gate.refuse_raw`.
// Settings render at spawn, so a running session keeps the list it started with.
//
// The open launch (Claude.OpenLaunch) starts a named interactive session with no prompt.
// An engine told no board directory writes a settings.json holding the prompt-cache TTL env.
// When the lym binary resolves, the file also holds the status line.
// Every other setting stays the worktree's.
// An engine told one writes a settings.json holding creel's hook delivery, the web hook and the session scope.
// It also writes an append-system-prompt file holding the creel trust sentence alone.
// Both go into the directory Runner.Open names.
// Its Stop delivery is the merged command without the recording, since an opened session has no events file.
// Claude Code stacks `--settings` over the worktree's own settings, so every other setting stays the worktree's.
// It carries `--dangerously-skip-permissions` on the fresh and the resume line alike;
// only a permission mode of `prompt` leaves it out, and an unknown mode refuses the open.
// Its resume line falls back to a fresh start under the same id:
// Claude Code keeps no transcript for a session that never took a turn.
//
// The session scope (scope.go) decides what a session loads besides lym's own text.
// It reads the `claude.session_scope` block.
// With `claude.session_scope.enabled` on, Prepare writes it into every run's settings.
// OpenLaunch writes it into an opened session's in a hub;
// Claude Code's `--settings` layer outranks the user's and the repository's settings, so the scope holds.
// A plugin is on exactly when the session preloads a skill of it; a plugin that is on lists all of its skills.
// That is because Claude Code honours `skillOverrides` for a plugin's skill only through its claude.ai skill sync.
// A session whose strand role is the orch's alone keeps its auto-memory, its git status block and every agent type.
// Every other session sets `includeGitInstructions` false and denies each type of `claude.session_scope.agents_off`,
// so its Agent tool lists none of them.
// The Agent tool itself stays in every session, so every agent keeps the same tool set.
// A config directory or plugins file the engine cannot read is logged and names no plugin.
// An opened session outside a hub gets no scope.
// Its settings hold the prompt-cache TTL env and, when the lym binary resolves, the status line.
//
// A replay corpus of real turn ends lives under testdata/corpus, one directory per case:
// transcript.jsonl, events.jsonl and case.yaml.
// The case.yaml gives the reading each turn end must get.
// For a turn the usage limit ended, it also gives the limit and reset the transcript readers must read.
// corpus_test.go replays every case directory through ParseEvents and shuttle's wait loop under an injected clock,
// so a new case joins without a code change.
//
// UserSetupSource resolves what a Claude session loads from the user's Claude setup.
// It serves another provider's session through shuttleengine's seam.
// It returns the user's global CLAUDE.md and each CLAUDE.md in a directory above the worktree root.
// The files come outermost first, with `@` imports expanded.
// It also returns a listing of the skills the session's scope turns on.
// A CLAUDE.md inside the root is left to the provider, which reads the worktree's own files.
// An unreadable global file is the one error; any other unreadable part is left out with a warning.
// The source also runs the `SessionStart` command hooks of each plugin the scope turns on, as Claude Code runs them.
// A hook that errors or times out is left out and listed as omitted, and a nil runner lists every hook as not run.
// RunPluginHook is the runner, bounded by a timeout, and registers no run process record.
// Bound: a hook left by a Prepare killed mid-run runs to its own end with no owner to end it.
//
// Prepare writes the launch manifest into the run directory once the launch line is built.
// Each item is a candidate whose delivery puts a text or hook command into an artifact:
// the settings document, the appended system prompt, the launch line or the anchor's marked CLAUDE.local.md.
// The manifest keeps a candidate only when the artifact as written holds it, so a dropped delivery drops its item.
// The instruction files, listed skills and session-start hooks the provider loads itself are listed as native.
package claudeengine
