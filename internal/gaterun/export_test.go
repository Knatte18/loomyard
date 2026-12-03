// export_test.go exposes to the external tests how a tied child's marker is formed.

package gaterun

var NewChildMarker = newChildMarker

// ChildMarkerToken returns the token this process puts in every tied child's marker.
func ChildMarkerToken() string {
	return childMarkerToken
}
