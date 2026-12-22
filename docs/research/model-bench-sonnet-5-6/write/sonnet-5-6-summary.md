# Admit a run row's agent only when an account has room for its session

A fresh launch on an `auto` Claude account was admitted on a forecast reaching one hour ahead,
so an agent admitted late in a window could meet the usage limit partway through its work.
A launch that a run row spawns is now judged over the length its session is expected to have,
and it waits, as a refused launch already does, until an account has that room.

The expected length is the 80th percentile of the started-to-ended spans of the same row's and role's sessions,
read from the usage records of archived runs of the same recipe and profile.
With a length, the five-hour window must forecast at most `claude.pacing.five_hour_target` over it,
and the seven-day window at most 100 %, each capped at the window's reset.
Fewer than five earlier runs, or records that cannot be read, leave the forecast as it was.

Design decisions:

- Usage is estimated as session length times the account's measured burn rate.
  The records hold tokens and dollars, which have no measured conversion into window percentage.
- A span includes the time a session sat idle, so the estimate leans long.
- A session too long to fit even a fresh window is judged without its length there, since it would otherwise wait forever.
- A reservation made for a run's start no longer admits a launch that has an expected length.
  The launch is judged again, and a refusal drops the reservation.
- Launches under an account letter, resumes and sessions no row spawns are admitted as before.
- One estimate reads at most the 30 newest matching runs within the newest 200 archive tags.

No test of this change has been run; the changed packages were only compiled with `go vet`.
The new top-level tests are `TestEstimateRowSpan`, covering the estimate,
and `TestRowEstimator_EstimatesFromTheArchivedRunsOfTheRecordsRepository`, covering the read of archived records.
To check by hand: how long one estimate takes at launch on a repository with many archive tags.

## Merge danger

**Door:** two-way
**Blast radius:** launches
