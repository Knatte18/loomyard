// launch.go builds the arguments of the "code" command that every platform's Launch runs.

package vscode

// launchArguments returns the arguments that open target in VS Code with every file in files beside it.
// They carry no flag, --disable-workspace-trust above all,
// so a folder the operator has not trusted opens in VS Code's restricted mode:
// its workspace tasks and restricted workspace settings stay off until the operator trusts it.
func launchArguments(target string, files []string) []string {
	return append([]string{target}, files...)
}
