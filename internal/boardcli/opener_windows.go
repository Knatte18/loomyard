// opener_windows.go names the page opener of Windows, which hands the launcher to the file protocol handler.

package boardcli

// openerName is the command that opens the launcher page.
const openerName = "rundll32"

// openerArgs returns the arguments openerName takes to open the launcher at path.
func openerArgs(path string) []string {
	return []string{"url.dll,FileProtocolHandler", path}
}
