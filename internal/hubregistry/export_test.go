// export_test.go exposes the repository lookup by shortname and the production area check to the external tests.

package hubregistry

// AreaOff is the production check that tells whether a hub's area is off.
var AreaOff = areaOff

// LookupRepository answers the repository name of the one hub in the records that recorded shortname.
// It refuses as Lookup does when the shortname names no hub or several, and as RepositoryName does after that.
func LookupRepository(records Records, shortname string) (string, error) {
	hubPath, err := records.Lookup(shortname)
	if err != nil {
		return "", err
	}
	return RepositoryName(hubPath)
}
