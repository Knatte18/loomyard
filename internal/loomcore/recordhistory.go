// recordhistory.go words and reads the trailer a decision record replace commits under.
// It also cuts the record's history at the newest replace that wrote it.

package loomcore

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
)

// RecordTrailerCommit is a records commit carrying a replace trailer.
type RecordTrailerCommit struct {
	// Position is the commit's first-parent position on the records branch.
	Position int
	// Value is the trailer's value.
	Value string
}

// RecordVersion is one committed version of a decision record.
type RecordVersion struct {
	// Position is the first-parent position of the commit that wrote the version.
	Position int
	// Data is the record's bytes at that commit.
	Data []byte
}

// SHA256Hex returns the lower-case hex sha256 of data.
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// RecordReplacedValue returns the replace trailer value of a replace by by that wrote written at rel.
// It is three fields separated by spaces: by, rel slash-separated and the sha256 of written.
func RecordReplacedValue(by, rel string, written []byte) string {
	return fmt.Sprintf("%s %s %s", by, filepath.ToSlash(rel), SHA256Hex(written))
}

// ParseRecordReplaced returns the record path and sha256 a replace trailer value names.
// ok is false for a value that is not three space-separated fields.
func ParseRecordReplaced(value string) (path, sum string, ok bool) {
	fields := strings.Fields(value)
	if len(fields) != 3 {
		return "", "", false
	}
	return fields[1], fields[2], true
}

// RecordHistoryFrom returns the versions of the record at rel that the dropped-entry check holds it to, newest first.
// trailers are the replace trailer commits and versions the record's first-parent history, both newest first.
// The newest trailer naming rel cuts the history.
// The result runs from the newest version at or before the trailer commit whose bytes hash to its sha256, onward.
// So whichever commit landed the replaced bytes first is the cut,
// and a later commit of the same bytes never is, which keeps a call recorded after the replace held to the record.
// A trailer naming another record is skipped, since a pair's history inherits its parent's commits.
// With no trailer naming rel, or none whose sha256 matches a version, the result is every version.
func RecordHistoryFrom(rel string, trailers []RecordTrailerCommit, versions []RecordVersion) [][]byte {
	for _, trailer := range trailers {
		path, sum, ok := ParseRecordReplaced(trailer.Value)
		if !ok || path != rel {
			continue
		}
		for i, version := range versions {
			if version.Position > trailer.Position || SHA256Hex(version.Data) != sum {
				continue
			}
			kept := make([][]byte, 0, i+1)
			for _, newer := range versions[:i+1] {
				kept = append(kept, newer.Data)
			}
			return kept
		}
		break
	}
	whole := make([][]byte, 0, len(versions))
	for _, version := range versions {
		whole = append(whole, version.Data)
	}
	return whole
}
