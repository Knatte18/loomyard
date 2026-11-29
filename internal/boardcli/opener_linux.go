// opener_linux.go names the page opener of Linux desktops, which runs xdg-open on the launcher.

package boardcli

// openerName is the command that opens the launcher page.
const openerName = "xdg-open"

// openerArgs returns the arguments openerName takes to open the launcher at path.
func openerArgs(path string) []string {
	return []string{path}
}
