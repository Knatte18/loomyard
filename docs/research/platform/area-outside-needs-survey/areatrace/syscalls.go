// syscalls.go knows which system calls take a path, what kind of access each is, and which Landlock right it needs.

package areatrace

import "strings"

// Kinds of access a path-taking call makes, as written in the outside-needs table.
const (
	kindExec   = "exec"
	kindWrite  = "write"
	kindRead   = "read"
	kindLookup = "lookup"
	// kindOpen marks an open call, whose kind is read or write depending on its flags.
	kindOpen = "open"
)

// rightNone is the right column of a call that needs no Landlock right.
const rightNone = "none"

// pathCall describes how a path-taking system call carries its path.
// With dirfd set, the first argument is a directory descriptor and the path is the second argument.
// Otherwise the path is the first argument.
type pathCall struct {
	dirfd bool
	kind  string
}

// pathCalls lists every system call whose path the tables record.
var pathCalls = map[string]pathCall{
	"execve":    {false, kindExec},
	"execveat":  {true, kindExec},
	"open":      {false, kindOpen},
	"openat":    {true, kindOpen},
	"openat2":   {true, kindOpen},
	"creat":     {false, kindOpen},
	"mkdir":     {false, kindWrite},
	"mkdirat":   {true, kindWrite},
	"unlink":    {false, kindWrite},
	"unlinkat":  {true, kindWrite},
	"rmdir":     {false, kindWrite},
	"rename":    {false, kindWrite},
	"renameat":  {true, kindWrite},
	"renameat2": {true, kindWrite},
	"symlink":   {false, kindWrite},
	"symlinkat": {false, kindWrite},
	"link":      {false, kindWrite},
	"linkat":    {true, kindWrite},
	"truncate":  {false, kindWrite},
	"chmod":     {false, kindWrite},
	"fchmodat":  {true, kindWrite},
	"fchmodat2": {true, kindWrite},
	"chown":     {false, kindWrite},
	"lchown":    {false, kindWrite},
	"fchownat":  {true, kindWrite},
	"mknod":     {false, kindWrite},
	"mknodat":   {true, kindWrite},

	"chdir":             {false, kindLookup},
	"chroot":            {false, kindLookup},
	"access":            {false, kindLookup},
	"faccessat":         {true, kindLookup},
	"faccessat2":        {true, kindLookup},
	"readlink":          {false, kindLookup},
	"readlinkat":        {true, kindLookup},
	"stat":              {false, kindLookup},
	"stat64":            {false, kindLookup},
	"lstat":             {false, kindLookup},
	"lstat64":           {false, kindLookup},
	"newfstatat":        {true, kindLookup},
	"fstatat64":         {true, kindLookup},
	"statx":             {true, kindLookup},
	"statfs":            {false, kindLookup},
	"statfs64":          {false, kindLookup},
	"utime":             {false, kindLookup},
	"utimes":            {false, kindLookup},
	"utimensat":         {true, kindLookup},
	"futimesat":         {true, kindLookup},
	"umount2":           {false, kindLookup},
	"name_to_handle_at": {true, kindLookup},
	"getxattr":          {false, kindLookup},
	"lgetxattr":         {false, kindLookup},
	"listxattr":         {false, kindLookup},
	"llistxattr":        {false, kindLookup},
	"setxattr":          {false, kindLookup},
	"lsetxattr":         {false, kindLookup},
	"removexattr":       {false, kindLookup},
	"lremovexattr":      {false, kindLookup},
}

// rightsByCall maps a system call to the Landlock right it needs, for the calls whose right does not depend on arguments.
var rightsByCall = map[string]string{
	"execve":    "execute",
	"execveat":  "execute",
	"mkdir":     "make_dir",
	"mkdirat":   "make_dir",
	"rmdir":     "remove_dir",
	"unlink":    "remove_file",
	"rename":    "refer_or_remove",
	"renameat":  "refer_or_remove",
	"renameat2": "refer_or_remove",
	"symlink":   "make_sym",
	"symlinkat": "make_sym",
	"link":      "refer",
	"linkat":    "refer",
	"mknod":     "make_node",
	"mknodat":   "make_node",
	"truncate":  "truncate",
	"ioctl":     "ioctl_dev",
	"kill":      "scope_signal",
	"tgkill":    "scope_signal",
	"tkill":     "scope_signal",
}

// requiredRight names the Landlock right a call needs.
// addr is the call's socket address when it has one.
func requiredRight(c call, addr sockAddr, hasAddr bool) string {
	switch c.name {
	case "open", "openat", "openat2", "creat":
		flags := openFlags(c)
		switch {
		case flags["O_CREAT"]:
			return "make_reg"
		case flags["O_WRONLY"] || flags["O_RDWR"]:
			return "write_file"
		case flags["O_DIRECTORY"]:
			return "read_dir"
		}
		return "read_file"
	case "unlinkat":
		if flagSet(c.argText)["AT_REMOVEDIR"] {
			return "remove_dir"
		}
		return "remove_file"
	case "connect", "sendto", "bind":
		if !hasAddr || addr.family != "AF_UNIX" {
			return rightNone
		}
		if c.name == "bind" {
			return "make_sock"
		}
		if addr.abstract {
			return "scope_abstract_unix_socket"
		}
		return "resolve_unix"
	}
	if right, ok := rightsByCall[c.name]; ok {
		return right
	}
	return rightNone
}

// accessKind returns the outside-needs kind of a path-taking call: exec, write, read or lookup.
func accessKind(c call, info pathCall) string {
	if info.kind != kindOpen {
		return info.kind
	}
	flags := openFlags(c)
	if flags["O_CREAT"] || flags["O_WRONLY"] || flags["O_RDWR"] {
		return kindWrite
	}
	return kindRead
}

// openFlags returns the flag names of an open call.
// The creat call has no flags argument and always creates.
func openFlags(c call) map[string]bool {
	if c.name == "creat" {
		return map[string]bool{"O_CREAT": true}
	}
	index := 1
	if c.name == "openat" || c.name == "openat2" {
		index = 2
	}
	if len(c.args) <= index {
		return nil
	}
	return flagSet(c.args[index])
}

// flagSet splits text into its identifier-like tokens, such as the names joined by '|' in a flags argument.
func flagSet(text string) map[string]bool {
	tokens := strings.FieldsFunc(text, func(r rune) bool {
		return !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	})
	set := make(map[string]bool, len(tokens))
	for _, token := range tokens {
		set[token] = true
	}
	return set
}

// pathArgument returns the path argument of a path-taking call, decoded, and the directory its descriptor names.
// dir is empty when the call has no directory descriptor or the descriptor shows no path.
// ok is false when the call has no quoted path, as with a descriptor-relative call on an empty path.
func (c call) pathArgument(info pathCall) (raw, dir string, ok bool) {
	index := 0
	if info.dirfd {
		index = 1
	}
	if len(c.args) <= index {
		return "", "", false
	}
	raw, ok = unquote(c.args[index])
	if !ok || raw == "" {
		return "", "", false
	}
	if info.dirfd {
		dir = bracketed(c.args[0])
	}
	return raw, dir, true
}

// bracketed returns the text between the first '<' and the last '>' of arg, the path strace -y shows for a descriptor.
func bracketed(arg string) string {
	open := strings.IndexByte(arg, '<')
	closing := strings.LastIndexByte(arg, '>')
	if open < 0 || closing < open {
		return ""
	}
	return arg[open+1 : closing]
}

// ioctlRequest returns the request argument of an ioctl call, or "?" when the call has none.
func ioctlRequest(c call) string {
	if len(c.args) < 2 {
		return "?"
	}
	return c.args[1]
}

// ioctlDevice returns the path strace shows for an ioctl's descriptor, or "?" when it shows none.
func ioctlDevice(c call) string {
	if len(c.args) == 0 {
		return "?"
	}
	if device := bracketed(c.args[0]); device != "" {
		return device
	}
	return "?"
}

// signalResource describes the target of a kill, tgkill or tkill call as "signal SIG to pid".
// For tgkill the pid is the thread group id.
func signalResource(c call) string {
	pidIndex, signalIndex := 0, 1
	if c.name == "tgkill" {
		signalIndex = 2
	}
	if len(c.args) <= signalIndex {
		return "?"
	}
	return "signal " + c.args[signalIndex] + " to " + c.args[pidIndex]
}
