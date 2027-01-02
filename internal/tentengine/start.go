// start.go builds the start of a program in a tent.

package tentengine

import (
	"bytes"
	"context"
	"errors"
)

// The flags of `tenter run`, of which `tenter show` takes withoutFlag too.
const (
	writeFlag   = "--write"
	withoutFlag = "--without"
	labelFlag   = "--label"
)

// Start is a program to run in a tent.
type Start struct {
	// Program is the program and its arguments; it holds at least the program.
	Program []string
	// Writable are the absolute paths of the folders the program may change, each of which exists.
	// With none, it may change all that the policy lets a tent write.
	Writable []string
	// WithoutPacks names the packs of the policy the tent is started without.
	WithoutPacks []string
	// Label is the full name of the agent the tent is for, empty for a tent of no agent.
	// The commands that run outside for the tent are taken for that agent's.
	Label string
}

// Command returns the command line that runs start in a tent of the hub.
// It does so once the hub's camp is up and its policy passes tenter's check.
// The program starts in the directory the command line is run in, which lies in the hub.
// On an error there is no tent, and the caller refuses the start with that error, which names its way forward.
func Command(ctx context.Context, geometry Geometry, start Start) ([]string, error) {
	tenter, err := tenterPath()
	if err != nil {
		return nil, err
	}
	if len(start.WithoutPacks) > 0 {
		help, err := readTenter(ctx, tenter, geometry.HubPath, "run", "--help")
		if err != nil {
			return nil, err
		}
		if !bytes.Contains(help, []byte(withoutFlag+" ")) {
			return nil, errors.New("a tent cannot start: the installed tenter cannot leave a pack out of one tent; way forward: the operator updates tenter to a release whose `tenter run --help` lists " + withoutFlag)
		}
	}
	if err := ensureCampFor(ctx, geometry, start.WithoutPacks); err != nil {
		return nil, err
	}
	return append([]string{tenter}, runArguments(start)...), nil
}

// runArguments returns the arguments with which tenter runs start.
func runArguments(start Start) []string {
	args := []string{"run"}
	for _, folder := range start.Writable {
		args = append(args, writeFlag, folder)
	}
	for _, pack := range start.WithoutPacks {
		args = append(args, withoutFlag, pack)
	}
	if start.Label != "" {
		args = append(args, labelFlag, start.Label)
	}
	return append(args, start.Program...)
}
