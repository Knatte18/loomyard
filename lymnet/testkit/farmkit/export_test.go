// export_test.go exposes the bounded read to the external tests with a deadline they choose.

package farmkit

// ReceiveWithin reads a frame under a deadline the test chooses.
var ReceiveWithin = receiveWithin
