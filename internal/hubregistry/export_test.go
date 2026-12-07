// export_test.go exposes the repository lookup by shortname and the production area check to the external tests.

package hubregistry

import "github.com/Knatte18/loomyard/internal/areaengine"

// AreaOff is the production check that tells whether the area of the hub at hubPath is off, in a pass of its own.
func AreaOff(proc areaengine.Proc, hubPath string) (bool, error) {
	return areaCheck(proc)(hubPath)
}

// LookupRepository answers the repository name of the one hub in the records that recorded shortname.
// It refuses as Lookup does when the shortname names no hub or several, and as RepositoryName does after that.
func LookupRepository(records Records, shortname string) (string, error) {
	hubPath, err := records.Lookup(shortname)
	if err != nil {
		return "", err
	}
	return RepositoryName(hubPath)
}
