// clause.go judges whether the words after a coordinating conjunction open an independent clause.
// The judgement is a word-list heuristic, not a parser: a plural noun may read as a verb.

package main

import (
	"regexp"
	"strings"
)

var (
	// clauseEndPattern matches a word that ends a clause or a sentence.
	clauseEndPattern = regexp.MustCompile("[.!?:,;][)\"'`]*$")

	subjectPronouns = wordSet("it", "they", "we", "he", "she", "i", "you", "this", "that", "these", "those", "there")
	determiners     = wordSet("the", "a", "an", "its", "their", "our", "his", "her", "my", "your", "each", "every", "any", "some", "no", "another", "both", "all")
	auxiliaries     = wordSet("is", "are", "was", "were", "be", "been", "has", "have", "had", "do", "does", "did", "can", "could", "will", "would", "shall", "should", "may", "might", "must")
)

// clauseWords returns the words up to and including the first one that ends with `,`, `;`, `:` or a sentence end.
// It returns all the words when none does.
func clauseWords(words []string) []string {
	for i, word := range words {
		if clauseEndPattern.MatchString(word) {
			return words[:i+1]
		}
	}
	return words
}

// opensClause reports whether the words after a coordinating conjunction open an independent clause:
// they start with a subject and hold a finite-verb candidate after the subject's head word.
// The subject is a subject or demonstrative pronoun, a determiner followed by a word, or a backticked identifier.
// The verb candidate is a closed set of auxiliaries and modals, or a word ending in `s` or `ed`.
// An uncertain case reads as no clause.
func opensClause(words []string) bool {
	if len(words) == 0 {
		return false
	}
	first := strings.ToLower(trimWordPunctuation(words[0]))
	headIndex := 0
	switch {
	case strings.HasPrefix(words[0], "`"):
	case subjectPronouns[first]:
	case determiners[first]:
		headIndex = 1
	default:
		return false
	}
	if headIndex+1 > len(words) {
		return false
	}
	for _, word := range words[headIndex+1:] {
		if isFiniteVerbCandidate(strings.ToLower(trimWordPunctuation(word))) {
			return true
		}
	}
	return false
}

// trimWordPunctuation removes the punctuation and backticks around a word.
func trimWordPunctuation(word string) string {
	return strings.Trim(word, ".,;:!?()\"'`")
}

// isFiniteVerbCandidate reports whether a lower-case word may be a finite verb:
// an auxiliary or modal, or a word ending in `s` or `ed`.
func isFiniteVerbCandidate(word string) bool {
	return auxiliaries[word] || strings.HasSuffix(word, "s") || strings.HasSuffix(word, "ed")
}

// wordSet returns a set that holds words.
func wordSet(words ...string) map[string]bool {
	set := make(map[string]bool, len(words))
	for _, word := range words {
		set[word] = true
	}
	return set
}
