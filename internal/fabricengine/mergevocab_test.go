// mergevocab_test.go pins that the merge surface stays side-free:
// the public result and options types, every named merge error's rendered message, and the closed guard-reason set.
// The enforcement walk `TestEnforcement_FabricVocabulary` in internal/lymcwd cannot cover this surface:
// internal/fabricengine sits inside that walk's owner set;
// a warp/weft leak into MergeResult, MergeOptions, or a named merge error would pass it silently.
//
// package fabricengine (in-package), not fabricengine_test, since the guard-error constructor is unexported.

package fabricengine

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// pinnedMergeReasons lists the closed guard-reason set.
// Every vocabulary and leak assertion over the set iterates it.
var pinnedMergeReasons = []string{
	fabriccore.MergeReasonAlreadyInProgress,
	fabriccore.MergeReasonUnresolvedConflicts,
	fabriccore.MergeReasonWorktreeDirty,
	fabriccore.MergeReasonNotSynced,
	fabriccore.MergeReasonSourceNotFound,
	fabriccore.MergeReasonNotFabricManaged,
	fabriccore.MergeReasonDetachedHead,
	fabriccore.MergeReasonAttemptIncomplete,
	fabriccore.MergeReasonConcludeLanded,
	fabriccore.MergeReasonRecordedMergeGone,
}

// mergeVocabHostPhrases lists the fabric-sense "host X" phrases the vocabulary decision polices.
// It mirrors hostPhrases in internal/lymcwd/enforcement_test.go.
// Each phrase is checked case-insensitively, in spaced and hyphenated form.
// A bare "host" is never policed on its own; see mergeVocabContainsHostPhrase.
var mergeVocabHostPhrases = []string{
	"host repo", "host repository", "host worktree", "host working tree",
	"host checkout", "host branch", "host junction", "host path", "host side", "host head",
}

// mergeVocabContainsBareToken reports whether s contains the bare token "weft" or "warp" as a substring.
// The match is case-insensitive.
// Substring matching, not whole-word matching, is deliberate: fabric has no other meaning for either token in this repo.
// The token set mirrors BareToken in internal/fabricvocab.
func mergeVocabContainsBareToken(s string) bool {
	lower := strings.ToLower(s)
	return strings.Contains(lower, "weft") || strings.Contains(lower, "warp")
}

// mergeVocabContainsHostPhrase reports whether s contains a fabric-sense "host" phrase.
// The match is case-insensitive and covers the spaced and hyphenated forms.
// It mirrors fabricSenseHostPhrase in internal/lymcwd/enforcement_test.go.
func mergeVocabContainsHostPhrase(s string) bool {
	lower := strings.ToLower(s)
	for _, phrase := range mergeVocabHostPhrases {
		if strings.Contains(lower, phrase) || strings.Contains(lower, strings.ReplaceAll(phrase, " ", "-")) {
			return true
		}
	}
	return false
}

// assertSideFree fails the test if s contains a bare weft/warp token or a fabric-sense host phrase.
// The label names s in the failure message.
func assertSideFree(t *testing.T, label, s string) {
	t.Helper()
	if mergeVocabContainsBareToken(s) {
		t.Errorf("%s = %q; contains a bare weft/warp token, which the merge surface must never expose", label, s)
	}
	if mergeVocabContainsHostPhrase(s) {
		t.Errorf("%s = %q; contains a fabric-sense host phrase, which the merge surface must never expose", label, s)
	}
}

// assertStructFieldsSideFree asserts that each exported field name and JSON tag of the struct value v is side-free.
// v must be a struct value, not a pointer.
func assertStructFieldsSideFree(t *testing.T, v any) {
	t.Helper()

	typ := reflect.TypeOf(v)
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		if !field.IsExported() {
			continue
		}
		assertSideFree(t, typ.Name()+"."+field.Name+" field name", field.Name)
		if tag, ok := field.Tag.Lookup("json"); ok {
			assertSideFree(t, typ.Name()+"."+field.Name+" json tag", tag)
		}
	}
}

// TestMergeVocabulary_ResultAndOptionsFieldsAreSideFree checks MergeResult and MergeOptions.
// Their exported field names and JSON tags must contain no warp/weft token and no fabric-sense host phrase.
// The enforcement walk permits warp/weft tokens inside fabricengine's own owner set.
// So this is the one check that catches a leak onto the public merge surface.
//
//testtiming:keep every exported field name and JSON tag of MergeResult and MergeOptions being free of warp/weft and host phrases; coverage of its blocks by other tests does not show an assertion of this
//lym:seam internal/fabriclayout#MergeResult
//lym:seam internal/fabriclayout#MergeOptions
func TestMergeVocabulary_ResultAndOptionsFieldsAreSideFree(t *testing.T) {
	tiergate.Require(t, 0)
	assertStructFieldsSideFree(t, fabriclayout.MergeResult{})
	assertStructFieldsSideFree(t, fabriclayout.MergeOptions{})
}

// TestMergeVocabulary_ErrorsAreSideFree checks a guard error carrying every reason and the dirty paths.
// Its Error() output is side-free by the same token check and names none of the dirt details.
//
//testtiming:keep a merge guard error carrying dirt rendering side-free and without the dirt details; coverage of its blocks by other tests does not show an assertion of this
func TestMergeVocabulary_ErrorsAreSideFree(t *testing.T) {
	tiergate.Require(t, 0)
	guardErr := newMergeGuardError(pinnedMergeReasons).withDirt("/hub/parent", []string{"a b.go"})
	assertSideFree(t, "(*MergeGuardError).Error()", guardErr.Error())
	for _, detail := range []string{"/hub/parent", "a b.go"} {
		if strings.Contains(guardErr.Error(), detail) {
			t.Errorf("(*MergeGuardError).Error() = %q; must not contain the dirt detail %q", guardErr.Error(), detail)
		}
	}
}

// TestMergeVocabulary_GuardReasonSetIsClosedAndSideFree asserts every member of pinnedMergeReasons.
// The closed guard-reason set must be side-free, including the bare "host " token, and path-free, with no "/" or "\".
//
//testtiming:keep every member of the closed guard-reason set being side-free and path-free; coverage of its blocks by other tests does not show an assertion of this
func TestMergeVocabulary_GuardReasonSetIsClosedAndSideFree(t *testing.T) {
	tiergate.Require(t, 0)
	for _, reason := range pinnedMergeReasons {
		assertSideFree(t, "guard reason", reason)
		assertNoVocabularyLeak(t, "guard reason", reason)
		if strings.ContainsAny(reason, `/\`) {
			t.Errorf("guard reason %q contains a path separator; the closed set must be path-free", reason)
		}
	}
}
