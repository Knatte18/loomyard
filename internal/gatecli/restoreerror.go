// restoreerror.go recognises the NuGet restore errors in a tier run's output.
// Such an error ends a .NET run before any test runs, and a rerun on the same packages ends the same way.

package gatecli

import "bytes"

// nugetRestoreErrors are the error lines NuGet prints when a restore cannot reach a package source.
// They are also those it prints when it cannot find a package or a version it needs.
// Their text can hold a resource-shortage marker, as NU1301 holds the socket's "Resource temporarily unavailable",
// but the cause is a package the restore lacks.
var nugetRestoreErrors = []string{"error NU1100", "error NU1101", "error NU1102", "error NU1103", "error NU1301"}

// nugetRestoreError returns the code of the first NuGet restore error that log holds, such as "NU1301".
// It returns "" when log holds none.
func nugetRestoreError(log []byte) string {
	for _, line := range nugetRestoreErrors {
		if bytes.Contains(log, []byte(line)) {
			return line[len("error "):]
		}
	}
	return ""
}
