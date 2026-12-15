// pickorder.go holds the account pick's one algorithm: its named factors and their weighted total.
// It also holds the order the pick takes the candidates in, and the record each pick writes to the session ledger.
// Adding a factor is an entry in pickFactors and its weight in the template; tuning one is a config change.

package claudeengine

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// The names of the pick's factors; each but roomFactor is a key of claude.pacing.weights.
const (
	weeklySpendFactor = "weekly_spend"
	windowRoomFactor  = "window_room"
	// roomFactor is the one factor a pick weighs while pacing is off.
	roomFactor = "room"
)

// minimumResetLead is the least time to a reset a factor divides by,
// so a window about to reset scores high but never divides by zero.
const minimumResetLead = time.Minute

// explainedPicks is how many of the latest picks an explanation shows.
const explainedPicks = 10

// pickFactor is one named input of the account pick.
type pickFactor struct {
	name string
	// score returns the factor's score of an account for a session and the inputs it scored by name.
	// A factor scores about 1 for an account at its own even reference, so equal weights give each a like share.
	score func(forecast accountForecast, session activeLaunch, pacing pacingSettings) (score float64, inputs map[string]float64)
}

// pickFactors are the factors a pick weighs while pacing is on, each by its weight in claude.pacing.weights.
var pickFactors = []pickFactor{
	{name: weeklySpendFactor, score: weeklySpendScore},
	{name: windowRoomFactor, score: windowRoomScore},
}

// roomOnly is the factor a pick weighs alone while pacing is off.
var roomOnly = pickFactor{name: roomFactor, score: roomScore}

// pickFactorNames returns the name of each factor a weight may name, in pickFactors order.
func pickFactorNames() []string {
	names := make([]string, 0, len(pickFactors))
	for _, factor := range pickFactors {
		names = append(names, factor.name)
	}
	return names
}

// weeklySpendScore scores how fast the account must burn to spend its weekly quota before the weekly reset.
// The headroom is 100 less the week's use.
// Once the sample log has measured how many weekly points a five-hour point uses, only the reachable headroom counts.
// That is what the five-hour windows left before the weekly reset can use, each paced to the five-hour target.
// The rest is lost.
// The score is that reachable headroom over the hours to the weekly reset, so the earliest weekly reset ranks first.
// It is taken as a multiple of the even pace, the whole quota spread over the week's length,
// so an account that must burn at that pace to spend its headroom scores 1.
// An account whose plan lacks the week scores 0.
func weeklySpendScore(forecast accountForecast, _ activeLaunch, pacing pacingSettings) (float64, map[string]float64) {
	week := forecast.window(sevenDayWindow)
	if week.lacking {
		return 0, nil
	}
	headroom := max(100-week.used, 0)
	reachable := headroom
	if five := forecast.window(fiveHourWindow); !five.lacking && forecast.weekPerWindowPoint > 0 {
		laterWindows := max(week.resetsIn-five.resetsIn, 0).Hours() / statusLineWindowLengths[fiveHourWindow].Hours()
		fivePoints := max(pacing.fiveHourTarget-five.used, 0) + laterWindows*pacing.fiveHourTarget
		reachable = min(headroom, fivePoints*forecast.weekPerWindowPoint)
	}
	hours := max(week.resetsIn, minimumResetLead).Hours()
	evenPace := usageLimitPercentage / statusLineWindowLengths[sevenDayWindow].Hours()
	return reachable / hours / evenPace, map[string]float64{"used": week.used, "headroom": headroom, "lost": headroom - reachable, "hours_to_reset": hours}
}

// windowRoomScore scores the room the five-hour window's forecast with the session leaves under the five-hour target.
// The room is taken as a share of the target, over the window's horizon as a share of the pacing horizon.
// The pacing horizon counts here as at most the window's five hours.
// So an unused window whose reset lies past that horizon scores 1,
// and a window near its reset scores higher, which spends room the reset would lose first.
// A five-hour window the account's plan lacks never binds: it forecasts 0% used and scores as an unused window.
func windowRoomScore(forecast accountForecast, session activeLaunch, pacing pacingSettings) (float64, map[string]float64) {
	five := forecast.window(fiveHourWindow)
	rate, _ := five.rates.rateOf(session, pacing.minimumActiveTime)
	withSession := five.forecast(rate)
	hours := max(five.horizon, minimumResetLead).Hours()
	reference := min(pacing.horizon, statusLineWindowLengths[fiveHourWindow]).Hours()
	return (pacing.fiveHourTarget - withSession) / pacing.fiveHourTarget * reference / hours, map[string]float64{
		"used": five.used, "burn": five.burn, "session_rate": rate, "horizon_hours": hours, "forecast": withSession,
	}
}

// roomScore scores the least headroom, 100 less the use, of the account's windows that bind.
func roomScore(forecast accountForecast, _ activeLaunch, _ pacingSettings) (float64, map[string]float64) {
	room := 100.0
	for _, window := range forecast.windows {
		if !window.lacking {
			room = min(room, 100-window.used)
		}
	}
	return room, map[string]float64{"room": room}
}

// factorScore is one factor's part in a candidate's total.
type factorScore struct {
	// Name is the factor's name.
	Name string `json:"name"`
	// Inputs maps each input the factor scored from to its value.
	Inputs map[string]float64 `json:"inputs,omitempty"`
	// Score is the factor's score.
	Score float64 `json:"score"`
	// Weight is the factor's weight in the total.
	Weight float64 `json:"weight"`
}

// pickCandidate is one account as a pick for a session weighs it.
type pickCandidate struct {
	account numberedAccount
	// refusal is why the account admits no session, empty when it admits one.
	refusal string
	// weekSpent reports that pacing is on and the account's seven-day window is at its limit.
	weekSpent bool
	// weekUsed is the percentage of the account's seven-day window used, 0 when its plan lacks that window.
	weekUsed float64
	// orchLimit is the seven-day percentage past which the account is kept for the orchs that run on it.
	orchLimit float64
	// blockedUntil is the time a usage limit blocks the account until; the zero time means no block.
	blockedUntil time.Time
	// factors holds each factor's part in the total, in factor order.
	factors []factorScore
	// total is the weighted sum of the factors' scores.
	total float64
}

// blocked reports whether a usage limit blocks the candidate at now.
func (c pickCandidate) blocked(now time.Time) bool {
	return c.blockedUntil.After(now)
}

// orderCandidates scores each forecast for a session of the kind and model session names.
// It returns the candidates in the order a pick takes them at now.
// An account a usage limit blocks comes after every other, the earliest block end first.
// Of the rest one that admits the session comes first, then the higher total, then the lower number.
// With pacing on, a refusing account whose seven-day window is at its limit comes after the other refusing ones.
// Such an account has no quota left to run a session on.
// While pacing is off the one factor is the least headroom, so the pick orders by room alone.
func orderCandidates(forecasts []accountForecast, session activeLaunch, pacing pacingSettings, now time.Time) []pickCandidate {
	factors, weights := pickFactors, pacing.weights
	if !pacing.enabled {
		factors, weights = []pickFactor{roomOnly}, map[string]float64{roomFactor: 1}
	}
	candidates := make([]pickCandidate, 0, len(forecasts))
	for _, forecast := range forecasts {
		candidate := pickCandidate{
			account: forecast.account, refusal: forecast.refusal(session, pacing, now),
			weekSpent: pacing.enabled && forecast.weekSpent(), weekUsed: forecast.window(sevenDayWindow).used,
			orchLimit: forecast.orchReserveLimit(pacing), blockedUntil: forecast.usage.BlockedUntil,
		}
		for _, factor := range factors {
			score, inputs := factor.score(forecast, session, pacing)
			weight := weights[factor.name]
			candidate.factors = append(candidate.factors, factorScore{Name: factor.name, Inputs: inputs, Score: score, Weight: weight})
			candidate.total += weight * score
		}
		candidates = append(candidates, candidate)
	}
	slices.SortStableFunc(candidates, func(a, b pickCandidate) int {
		aBlocked, bBlocked := a.blocked(now), b.blocked(now)
		if aBlocked || bBlocked {
			return cmp.Or(falseFirst(aBlocked, bBlocked), a.blockedUntil.Compare(b.blockedUntil), cmp.Compare(a.account.number, b.account.number))
		}
		return cmp.Or(falseFirst(a.refusal != "", b.refusal != ""), falseFirst(a.weekSpent, b.weekSpent),
			cmp.Compare(b.total, a.total), cmp.Compare(a.account.number, b.account.number))
	})
	return candidates
}

// fitOrder returns order with each admitting candidate refused whose account has no room for session to run for expected,
// and the admitting candidates again ahead of the refusing ones, each group keeping its order.
// forecasts holds the forecast of every candidate's account.
func fitOrder(order []pickCandidate, forecasts []accountForecast, session activeLaunch, expected time.Duration, pacing pacingSettings) []pickCandidate {
	for i, candidate := range order {
		if candidate.refusal == "" {
			order[i].refusal = forecastsOf(forecasts, []numberedAccount{candidate.account})[0].fitRefusal(session, expected, pacing)
		}
	}
	slices.SortStableFunc(order, func(a, b pickCandidate) int { return falseFirst(a.refusal != "", b.refusal != "") })
	return order
}

// holdOrchReserve returns order with the orch reserve held against a task session.
// orchs holds the numbers of the accounts the hub's orchs run on.
// An admitting candidate among them whose seven-day window is used past its orch limit is refused.
// That limit leaves the orchs the room they are forecast to need until the window's reset.
// It is never under the orch reserve.
// The refused candidate then ranks first of the refusing ones.
// That happens only while another candidate that holds a login admits the session.
// The account numbered exclude, which the pick never takes, is no such candidate; 0 excludes none.
// With no such other candidate, or with pacing off, order is returned as it is,
// so the session falls back to an account the orchs run on.
func holdOrchReserve(order []pickCandidate, orchs map[int]bool, exclude int, pacing pacingSettings, holdsLogin func(numberedAccount) bool) []pickCandidate {
	held := func(candidate pickCandidate) bool {
		return candidate.refusal == "" && orchs[candidate.account.number] && candidate.weekUsed > candidate.orchLimit
	}
	otherAdmits := slices.ContainsFunc(order, func(candidate pickCandidate) bool {
		return candidate.refusal == "" && !held(candidate) && candidate.account.number != exclude && holdsLogin(candidate.account)
	})
	if !pacing.enabled || !otherAdmits {
		return order
	}
	for i, candidate := range order {
		if held(candidate) {
			order[i].refusal = fmt.Sprintf("%s is %s%% used, past the %s%% that leaves the hub's orchs their reserve, and another account admits the session",
				sevenDayWindow, percentText(candidate.weekUsed), percentText(candidate.orchLimit))
		}
	}
	slices.SortStableFunc(order, func(a, b pickCandidate) int { return falseFirst(a.refusal != "", b.refusal != "") })
	return order
}

// falseFirst orders false before true.
func falseFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// reason says why a pick takes the candidate: whether it admits the session, its total and each factor's weighted score.
func (c pickCandidate) reason() string {
	admits := "admits the session"
	if c.refusal != "" {
		admits = "no account with a login admits the session, and it ranks first of them though " + c.refusal
	}
	return fmt.Sprintf("%s; total %s: %s", admits, scoreText(c.total), factorsText(c.factors, false))
}

// factorsText names each factor with its score and weight, and with withInputs its inputs too.
func factorsText(factors []factorScore, withInputs bool) string {
	parts := make([]string, 0, len(factors))
	for _, factor := range factors {
		part := fmt.Sprintf("%s %s × %s", factor.Name, scoreText(factor.Score), scoreText(factor.Weight))
		if withInputs && len(factor.Inputs) > 0 {
			var inputs []string
			for _, name := range slices.Sorted(maps.Keys(factor.Inputs)) {
				inputs = append(inputs, name+" "+scoreText(factor.Inputs[name]))
			}
			part += " (" + strings.Join(inputs, ", ") + ")"
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, ", ")
}

// scoreText renders a score rounded to two decimals, with no trailing zero.
func scoreText(score float64) string {
	return strconv.FormatFloat(math.Round(score*100)/100, 'f', -1, 64)
}

// pickRecord is one account pick as the session ledger keeps it.
type pickRecord struct {
	// At is when the pick ran.
	At time.Time `json:"at"`
	// Kind is the kind of the session the pick was for, empty when the pick knew none.
	Kind string `json:"kind,omitempty"`
	// Model is the model key of the session the pick was for, empty when the pick knew none.
	Model string `json:"model,omitempty"`
	// Candidates holds each account the pick weighed, in the order it took them.
	Candidates []pickedCandidate `json:"candidates"`
}

// pickedCandidate is one account a recorded pick weighed.
type pickedCandidate struct {
	// Account is the account's number.
	Account int `json:"account"`
	// Factors holds each factor's inputs, score and weight.
	Factors []factorScore `json:"factors"`
	// Total is the weighted sum of the factors' scores.
	Total float64 `json:"total"`
	// Admitted reports that the account admitted the session.
	Admitted bool `json:"admitted"`
	// Refusal is why the account admitted no session, empty when it admitted one.
	Refusal string `json:"refusal,omitempty"`
	// Chosen marks the account the pick took.
	Chosen bool `json:"chosen,omitempty"`
}

// newPickRecord records a pick at now for session over the candidates in order, which took the account numbered chosen.
func newPickRecord(order []pickCandidate, chosen int, session activeLaunch, now time.Time) pickRecord {
	record := pickRecord{At: now, Kind: session.Kind, Model: session.Model, Candidates: make([]pickedCandidate, 0, len(order))}
	for _, candidate := range order {
		record.Candidates = append(record.Candidates, pickedCandidate{
			Account: candidate.account.number, Factors: candidate.factors, Total: candidate.total,
			Admitted: candidate.refusal == "", Refusal: candidate.refusal, Chosen: candidate.account.number == chosen,
		})
	}
	return record
}

// lines renders the record as one line naming the pick and one line per candidate with its factors and their inputs.
func (r pickRecord) lines() []string {
	session := "a session of no known kind"
	if r.Kind != "" || r.Model != "" {
		session = fmt.Sprintf("kind %s, model %s", cmp.Or(r.Kind, "unnamed"), cmp.Or(r.Model, "unnamed"))
	}
	lines := []string{fmt.Sprintf("pick at %s for %s:", r.At.UTC().Format(time.RFC3339), session)}
	for _, candidate := range r.Candidates {
		verdict := "admitted"
		if !candidate.Admitted {
			verdict = "refused: " + candidate.Refusal
		}
		chosen := ""
		if candidate.Chosen {
			chosen = "chosen, "
		}
		lines = append(lines, fmt.Sprintf("  [%d] %s%s; total %s: %s", candidate.Account, chosen, verdict, scoreText(candidate.Total), factorsText(candidate.Factors, true)))
	}
	return lines
}

// judgeAccounts returns the forecast of each of accounts at now, in their order, with the pacing settings it applied.
// It reads the machine-wide usage records, the session ledger and each account's sample log.
// It first takes a reading itself of each account whose stored reading is stale.
func (c *Claude) judgeAccounts(accounts []numberedAccount) ([]accountForecast, pacingSettings, error) {
	c.refreshStaleReadings(accounts)
	return c.judgeStoredAccounts(accounts)
}

// judgeStoredAccounts returns the forecast of each of accounts at now, in their order, from the stored readings alone.
// It also returns the pacing settings it applied.
// It reads the machine-wide usage records, the session ledger and each account's sample log.
func (c *Claude) judgeStoredAccounts(accounts []numberedAccount) ([]accountForecast, pacingSettings, error) {
	dir, err := c.machineDir()
	if err != nil {
		return nil, pacingSettings{}, err
	}
	ledger, err := readCacheRecord[sessionLedger](ledgerPath(dir))
	if err != nil {
		return nil, pacingSettings{}, fmt.Errorf("claudeengine: read the session ledger: %w", err)
	}
	return c.judgeAccountsOver(accounts, ledger)
}

// judgeAccountsOver returns the forecast of each of accounts at now, in their order, over the session ledger ledger.
// It also returns the pacing settings it applied.
// It reads the machine-wide usage records and each account's sample log, and never the ledger file.
// A caller that holds the ledger's lock judges over the ledger it is about to write.
func (c *Claude) judgeAccountsOver(accounts []numberedAccount, ledger sessionLedger) ([]accountForecast, pacingSettings, error) {
	pacing, err := c.pacing()
	if err != nil {
		return nil, pacingSettings{}, err
	}
	usage, err := c.accountUsage(accounts)
	if err != nil {
		return nil, pacingSettings{}, err
	}
	dir, err := c.machineDir()
	if err != nil {
		return nil, pacingSettings{}, err
	}
	now := c.now()
	forecasts := make([]accountForecast, 0, len(accounts))
	for _, account := range accounts {
		log, err := readCacheRecord[sampleLog](samplePath(dir, account.id()))
		if err != nil {
			return nil, pacingSettings{}, fmt.Errorf("claudeengine: read the sample log of account %s: %w", account.id(), err)
		}
		forecasts = append(forecasts, forecastAccount(account, usage[account.id()], log.Samples, ledger, pacing, now))
	}
	return forecasts, pacing, nil
}

// recordPick appends record to the session ledger, pruning the picks and reservations older than ledgerPruneAge.
// A ledger that does not write is logged and the pick stands, since the record only explains it.
func (c *Claude) recordPick(record pickRecord) {
	dir, err := c.machineDir()
	if err == nil {
		err = updateCacheRecord(ledgerPath(dir), func(ledger sessionLedger) (sessionLedger, error) {
			ledger.Picks = append(ledger.Picks, record)
			ledger.pruneRecords(record.At)
			return ledger, nil
		})
	}
	if err != nil {
		logger.Warn("claudeengine: the account pick's record was not written to the session ledger", "err", err)
	}
}
