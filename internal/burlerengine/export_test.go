// export_test.go exposes an unexported record move to the external test package.

package burlerengine

// KeepAssistReports is the move that copies a done assistant's report beside the review file.
var KeepAssistReports = keepAssistReports
