// pair.go finds where each test of the base is at the head: in place, moved, renamed or carried by other tests.

package lostchecks

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// movedLikeness is how alike two tests of one name in different files must read for the one to be the other moved.
	// Names such as "renders" repeat across files, so a name alone proves nothing.
	// It is also the floor for two tests of one file where the name of one extends the other's by further words.
	movedLikeness = 0.3
	// renamedLikeness is how alike two tests of different names must read for the one to be the other renamed.
	renamedLikeness = 0.6
	// carriedShare is the share of a test's own lines that other tests must have gained to carry it.
	carriedShare = 0.6
	// ownLineLength is the length from which a line says enough to be a test's own.
	ownLineLength = 12
)

// pairing maps each base test to the head test it became.
type pairing struct {
	headOf map[*testCase]*testCase
	baseOf map[*testCase]*testCase
}

// pairTests pairs the base tests with the head tests they became:
// first by file and name, then by name across files, then by a longer or shorter name in one file, then by text alone.
func pairTests(base, head []*testCase) pairing {
	pairs := pairing{headOf: map[*testCase]*testCase{}, baseOf: map[*testCase]*testCase{}}
	pairs.match(base, head, 0, func(b, h *testCase) bool { return b.name == h.name && b.path == h.path })
	pairs.match(base, head, movedLikeness, func(b, h *testCase) bool { return b.name == h.name })
	pairs.match(base, head, movedLikeness, func(b, h *testCase) bool {
		return b.path == h.path && (extendsName(h.name, b.name) || extendsName(b.name, h.name))
	})
	pairs.match(base, head, renamedLikeness, func(b, h *testCase) bool { return true })
	return pairs
}

// extendsName reports whether longer is shorter followed by further words:
// what follows shorter opens with neither a lowercase letter nor a digit.
func extendsName(longer, shorter string) bool {
	rest, ok := strings.CutPrefix(longer, shorter)
	if !ok || shorter == "" {
		return false
	}
	next, _ := utf8.DecodeRuneInString(rest)
	return !unicode.IsLower(next) && !unicode.IsDigit(next)
}

// match pairs the unpaired tests that may pair and are at least floor alike, the most alike first.
func (p pairing) match(base, head []*testCase, floor float64, mayPair func(b, h *testCase) bool) {
	type candidate struct {
		base, head *testCase
		likeness   float64
	}
	var candidates []candidate
	for _, b := range base {
		if p.headOf[b] != nil {
			continue
		}
		for _, h := range head {
			if p.baseOf[h] != nil || !mayPair(b, h) {
				continue
			}
			if score := likeness(b.words, h.words); score >= floor {
				candidates = append(candidates, candidate{b, h, score})
			}
		}
	}
	slices.SortStableFunc(candidates, func(a, b candidate) int { return cmp.Compare(b.likeness, a.likeness) })
	for _, found := range candidates {
		if p.headOf[found.base] == nil && p.baseOf[found.head] == nil {
			p.headOf[found.base], p.baseOf[found.head] = found.head, found.base
		}
	}
}

// likeness returns the share of the words of two texts that they have in common, from 0 to 1.
func likeness(a, b map[string]int) float64 {
	shared, total := 0, 0
	for word, count := range a {
		shared += min(count, b[word])
		total += count
	}
	for _, count := range b {
		total += count
	}
	if total == 0 {
		return 1
	}
	return 2 * float64(shared) / float64(total)
}

// carriers finds the head tests that took over the lines of a removed test.
type carriers struct {
	// baseTests counts the base tests that hold each line.
	baseTests map[string]int
	// gained maps each line to the first head test that gained it.
	gained map[string]*testCase
}

// newCarriers returns the carriers of a change whose tests are paired by pairs.
func newCarriers(base, head []*testCase, pairs pairing) carriers {
	found := carriers{baseTests: map[string]int{}, gained: map[string]*testCase{}}
	for _, test := range base {
		for line := range lineSet(test) {
			found.baseTests[line]++
		}
	}
	for _, test := range head {
		held := map[string]bool{}
		if before := pairs.baseOf[test]; before != nil {
			held = lineSet(before)
		}
		for _, line := range test.lines {
			if !held[line] && found.gained[line] == nil {
				found.gained[line] = test
			}
		}
	}
	return found
}

// carrierOf returns the head test that gained most of the lines only removed held, and nil when too few were gained.
func (c carriers) carrierOf(removed *testCase) *testCase {
	own, carried := 0, 0
	gains := map[*testCase]int{}
	var most *testCase
	for _, line := range removed.lines {
		if len(line) < ownLineLength || c.baseTests[line] > 1 {
			continue
		}
		own++
		if carrier := c.gained[line]; carrier != nil {
			carried++
			if gains[carrier]++; most == nil || gains[carrier] > gains[most] {
				most = carrier
			}
		}
	}
	if own == 0 || float64(carried) < carriedShare*float64(own) {
		return nil
	}
	return most
}

// lineSet returns the distinct lines of test.
func lineSet(test *testCase) map[string]bool {
	set := make(map[string]bool, len(test.lines))
	for _, line := range test.lines {
		set[line] = true
	}
	return set
}
