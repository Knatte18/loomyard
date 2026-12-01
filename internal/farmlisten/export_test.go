// export_test.go exposes to the external tests the rule that sends a farm the Go distribution, and the stream it sends.

package farmlisten

var (
	SendsGo     = sendsGo
	WriteGoRoot = writeGoRoot
)
