// condition.go holds an entry's render condition, its tolerant JSON encoding, and its check at a render.

package heddleengine

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
)

// Condition narrows the repositories an entry renders in.
// Tracks is a glob: the entry renders only in a repository that tracks a file matching it.
// The glob is a git pathspec read from the repository's top, where `*` also matches `/`,
// so `*.ipynb` matches a notebook in any directory.
// Unknown holds the condition keys this binary does not know, each with its raw JSON value.
// They are written back after the known keys and ignored at a render.
type Condition struct {
	Tracks  string
	Unknown map[string]json.RawMessage
}

// conditionKeys is the set of JSON keys Condition declares.
var conditionKeys = map[string]bool{"tracks": true}

// conditionWire is the known part of Condition's JSON form.
type conditionWire struct {
	Tracks string `json:"tracks,omitempty"`
}

// MarshalJSON encodes the known keys, then the Unknown ones in key order.
func (c Condition) MarshalJSON() ([]byte, error) {
	object, err := json.Marshal(conditionWire{Tracks: c.Tracks})
	if err != nil {
		return nil, err
	}
	return appendUnknown(object, c.Unknown)
}

// UnmarshalJSON decodes the known keys and keeps every other key raw.
func (c *Condition) UnmarshalJSON(data []byte) error {
	var known conditionWire
	if err := json.Unmarshal(data, &known); err != nil {
		return err
	}
	unknown, err := unknownKeys(data, conditionKeys)
	if err != nil {
		return err
	}
	*c = Condition{Tracks: known.Tracks, Unknown: unknown}
	return nil
}

// conditionText returns the JSON form of c, and the empty string for no condition.
// It is the value the Bolt replayer compares and reports for an entry's condition.
func conditionText(c *Condition) string {
	if c == nil {
		return ""
	}
	data, err := json.Marshal(c)
	if err != nil {
		panic(fmt.Sprintf("heddleengine: a decoded condition did not encode: %v", err))
	}
	return string(data)
}

// validateCondition refuses a condition that names nothing, and a glob that is no plain pattern.
// A condition holding only keys this binary does not know passes, since a newer binary wrote it.
func validateCondition(slug string, c *Condition) error {
	if c == nil {
		return nil
	}
	if c.Tracks == "" {
		if len(c.Unknown) > 0 {
			return nil
		}
		return fmt.Errorf("entry %q has a condition that names nothing; way forward: give --when-tracks a glob, or clear the condition with --when-tracks ''", slug)
	}
	if strings.HasPrefix(c.Tracks, ":") {
		return fmt.Errorf("entry %q has the condition glob %q, which opens with git's pathspec magic; way forward: give a plain glob such as *.ipynb", slug, c.Tracks)
	}
	if _, err := path.Match(c.Tracks, ""); err != nil {
		return fmt.Errorf("entry %q has the condition glob %q, which does not parse: %v; way forward: give a glob such as *.ipynb", slug, c.Tracks, err)
	}
	return nil
}

// TrackQuery reports whether the repository a render serves tracks a file matching glob.
type TrackQuery func(glob string) (bool, error)

// trackQueryAt returns the query of the repository holding anchor, which asks git once per glob.
// An empty anchor names no repository, which tracks nothing.
func trackQueryAt(anchor string) TrackQuery {
	asked := map[string]bool{}
	return func(glob string) (bool, error) {
		if anchor == "" {
			return false, nil
		}
		if held, seen := asked[glob]; seen {
			return held, nil
		}
		held, err := fabricengine.TracksMatching(anchor, glob)
		if err != nil {
			return false, err
		}
		asked[glob] = held
		return held, nil
	}
}

// applicable returns the entries whose condition holds for the repository tracks answers for, in their order.
// An entry with no condition, or with only condition keys this binary does not know, always holds.
// A condition the query cannot answer leaves its entry out with a warning naming the cause.
func applicable(entries []LayeredEntry, tracks TrackQuery) (kept []LayeredEntry, warnings []string) {
	for _, entry := range entries {
		if entry.When == nil || entry.When.Tracks == "" {
			kept = append(kept, entry)
			continue
		}
		held, err := tracks(entry.When.Tracks)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("entry %q is left out, since whether the repository tracks a file matching %s did not read: %v; way forward: run `%s` once git answers", entry.Slug, entry.When.Tracks, err, renderVerb))
			continue
		}
		if held {
			kept = append(kept, entry)
		}
	}
	return kept, warnings
}
