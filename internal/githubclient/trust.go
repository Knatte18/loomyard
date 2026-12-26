// trust.go holds the one rule for which GitHub accounts' text counts as the operator's own.

package githubclient

import (
	"slices"
	"strings"
)

// TrustsAuthor reports whether text by the account author counts as the operator's own.
// It does when author is tokenLogin, the login of the token's own account, or one of trustedLogins.
// A trusted login matches in any letter case, as GitHub reads logins.
// An empty author, one GitHub does not name, is never trusted, even by a blank trusted login.
func TrustsAuthor(author, tokenLogin string, trustedLogins []string) bool {
	if author == "" {
		return false
	}
	return author == tokenLogin || slices.ContainsFunc(trustedLogins, func(trusted string) bool { return strings.EqualFold(trusted, author) })
}
