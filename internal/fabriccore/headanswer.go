// headanswer.go holds the rule of when a kept answer about a code HEAD still holds.

package fabriccore

// HeadAnswerKept reports whether the answer kept for keptHead and keptSHA still answers the question of head and sha.
// The answer is a function of those two commits, so it holds while both are unchanged.
func HeadAnswerKept(keptHead, keptSHA, head, sha string) bool {
	return keptHead == head && keptSHA == sha
}
