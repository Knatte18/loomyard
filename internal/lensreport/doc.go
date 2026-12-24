// Package lensreport names the files that hold the report of each lens fork of a lens review.
// The naming lets an audit read every report from the run records.
// A report sits beside the record of its lens review, named from the record's stem:
// `<stem>.lens-<lens>.md`.
// PathPattern renders that name for any lens, and Path renders it for one lens.
// IsReportName tells a record's reports from the other files in its directory.
// The package writes no report; a report has the format the `twill-lens-report-spec` spec defines.
// SpecName names that spec, and Returned reads a report's outcome, the one part of a report the package reads.
// It imports the standard library only,
// so any package can share the naming.
package lensreport
