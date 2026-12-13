// gitconfig.go finds, for the fork audit, the config keys a git call names and whether one may redirect a push.
// It reads the arguments of git config and the settings given with -c, --config-env and git clone --config.

package burlerengine

import (
	"slices"
	"strings"
)

// gitPushRedirectKeyPrefixes holds the prefixes of the config keys that can change where a push goes.
// An include key counts because the file it names may hold any of the others.
var gitPushRedirectKeyPrefixes = []string{"remote.", "url.", "branch.", "include.", "includeif."}

// gitConfigValuedLongOptions holds the git config long options whose value is the following word.
// That word is never read as a key.
var gitConfigValuedLongOptions = []string{"--file", "--blob", "--type", "--default", "--comment", "--value", "--url"}

// gitConfigValuedShortLetters holds the git config short options that take a value.
const gitConfigValuedShortLetters = "ft"

// gitCloneValuedShortLetters holds the git clone short options that take a value.
const gitCloneValuedShortLetters = "obujc"

// gitConfigSubcommands holds the git config subcommands, each written before the key it acts on.
var gitConfigSubcommands = map[string]bool{
	"list": true, "get": true, "set": true, "unset": true, "rename-section": true, "remove-section": true, "edit": true,
}

// namesPushRedirectKey reports whether a word of words names a config key that can change where a push goes.
// A word counts alone, as a key=value pair, or as the value of a --name=value option.
func namesPushRedirectKey(words []string) bool {
	for _, word := range words {
		if _, value, attached := strings.Cut(word, "="); attached && strings.HasPrefix(word, "--") {
			word = value
		}
		lower := strings.ToLower(word)
		for _, prefix := range gitPushRedirectKeyPrefixes {
			if strings.HasPrefix(lower, prefix) {
				return true
			}
		}
	}
	return false
}

// settingMayRedirectPush reports whether setting may change where a push goes.
// setting is a key=value pair given with -c, --config-env or a git clone --config.
// It may when its key names a push-redirect key or holds text the audit did not expand.
func settingMayRedirectPush(setting string) bool {
	key, _, _ := strings.Cut(setting, "=")
	return namesPushRedirectKey([]string{key}) || isUnexpandedShellWord(key)
}

// isUnexpandedShellWord reports whether word still holds a $ or a backquote, so the value the shell gives it is unknown.
func isUnexpandedShellWord(word string) bool {
	return strings.ContainsAny(word, "$`")
}

// readGitConfigArgs splits args, the words after git config, the way git's option parser reads them.
// keys holds the words that name the key or section the call acts on:
// a subcommand such as set stands before the key, and a rename-section names two sections.
// options holds every option word and option value, none of which is read as a key.
func readGitConfigArgs(args []string) (keys, options []string) {
	var operands []string
	renames := false
	for i := 0; i < len(args); i++ {
		word := args[i]
		if word == "--" {
			operands = append(operands, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(word, "-") {
			operands = append(operands, word)
			continue
		}
		options = append(options, word)
		// A shorter prefix than --ren is ambiguous, which git refuses.
		renames = renames || len(word) >= len("--ren") && strings.HasPrefix("--rename-section", word)
		if gitConfigOptionTakesNextWord(word) && i+1 < len(args) {
			i++
			options = append(options, args[i])
		}
	}
	if len(operands) > 0 && gitConfigSubcommands[operands[0]] {
		renames = operands[0] == "rename-section"
		operands = operands[1:]
	}
	if renames {
		return operands[:min(len(operands), 2)], options
	}
	return operands[:min(len(operands), 1)], options
}

// gitConfigOptionTakesNextWord reports whether a git config option word takes the following word as its value.
// Git accepts a long option by any prefix that names it alone and refuses an ambiguous one,
// so every prefix of a valued option counts.
// In a short-option cluster the first valued letter takes the rest of the word.
// It takes the next word when it ends the cluster.
func gitConfigOptionTakesNextWord(option string) bool {
	if strings.HasPrefix(option, "--") {
		return len(option) > len("--") && slices.ContainsFunc(gitConfigValuedLongOptions, func(name string) bool {
			return strings.HasPrefix(name, option)
		})
	}
	at := strings.IndexAny(option, gitConfigValuedShortLetters)
	return at > 0 && at == len(option)-1
}

// cloneConfigValues returns the settings args, the words after git clone, give with -c or --config,
// and the word of args each setting stands in.
// Any prefix of --config names it, and -c may stand inside a short-option cluster.
// Only these can set a config key; the source and directory operands are never keys.
func cloneConfigValues(args []string) (settings, words []string) {
	for i, arg := range args {
		value, attached, named := cutCloneConfigOption(arg)
		switch {
		case !named:
		case attached:
			settings, words = append(settings, value), append(words, arg)
		case i+1 < len(args):
			settings, words = append(settings, args[i+1]), append(words, args[i+1])
		}
	}
	return settings, words
}

// cutCloneConfigOption reports whether arg, a word after git clone, is the option that sets a config key.
// When it is, attached reports whether arg itself holds the setting, returned as value.
func cutCloneConfigOption(arg string) (value string, attached, named bool) {
	if strings.HasPrefix(arg, "--") {
		name, value, attached := strings.Cut(arg, "=")
		return value, attached, len(name) > len("--") && strings.HasPrefix("--config", name)
	}
	at := strings.IndexAny(arg, gitCloneValuedShortLetters)
	if !strings.HasPrefix(arg, "-") || at < 1 || arg[at] != 'c' {
		return "", false, false
	}
	return arg[at+1:], at < len(arg)-1, true
}
