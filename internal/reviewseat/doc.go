// Package reviewseat runs one assistant's review of a lead's product inside a single seat table.
// The reviewer is an assistant seat that waits for a release, reads the product and writes a report.
// The report's first line is an approved or a findings verdict.
// The package gives the reviewer's own gate over that report,
// and the lead's gate entry that releases the reviewer once the product passed the lead's earlier gates.
// That entry holds the lead's turn end until the review has ended, and hands the lead the findings once.
//
// The files of one review sit in one never-tracked review directory:
// the report, the end marker the seat engine writes when the reviewer's run ends,
// and the records of the release and of the findings' delivery.
// A fresh spawn of the table removes the two records, so the review runs again on the new session's product.
//
// The table builder that owns a review builds the reviewer's seat itself from its own config.
// It wires this package's gates and reset around that seat.
package reviewseat
