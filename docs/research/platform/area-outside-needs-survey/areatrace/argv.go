// argv.go holds the strace command line the tables are built for.

package areatrace

// StraceArgv returns the strace command line that records a process tree for BuildTables.
// A caller appends the traced command.
// With -ff and -o, strace writes one file per traced thread, named outputPrefix + "." + the thread id.
// It sets no seccomp filter on the traced processes, since a filter would change what is measured.
func StraceArgv(outputPrefix string) []string {
	return []string{
		"strace", "-f", "-ff", "-ttt", "-y", "-s", "4096",
		"-e", "trace=%file,%process,connect,bind,sendto,ioctl,kill,tgkill,tkill,landlock_restrict_self",
		"-o", outputPrefix,
	}
}
