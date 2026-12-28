// Package secretpath decides whether a repository-relative path names a secret file.
// Such a file, for example a `.env` file or a private key, must never reach a commit or origin.
// lym ships a fixed pattern list, which matches names in any case and passes the example forms of a `.env` file.
// A hub adds its own patterns, which match in the case they are written in and never lift a shipped one.
// It imports the standard library only.
package secretpath
