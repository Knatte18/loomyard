// handpush.go runs a push given as git's own arguments, once the caller has admitted what it would send.

package gitrepo

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
)

// ErrNothingToPush is matched with errors.Is against the error of a push whose arguments name no ref to push.
var ErrNothingToPush = errors.New("gitrepo: the push names no ref")

// PushArgs runs `git push` with args once admit accepts what it would send, and returns the refspecs it sent.
// A deletion's refspec has no source.
// admit gets the object name of each source origin would take, deletions left out, each a commit or a tag of one;
// its error stops the push and is returned as it is.
// A source that names no commit is refused, and so is a flag that negates the dry run or pushes submodules.
// A push that would send nothing new runs all the same, and returns no refspec.
// A ref that moves while admit runs stops the push.
// One that moves between the last comparison and the transfer is sent as it then stands.
func (r *Repo) PushArgs(args []string, admit func(sources []string) error) ([]string, error) {
	if err := refuseUncheckablePushFlags(args); err != nil {
		return nil, err
	}
	planned, err := r.planPush(args)
	if err != nil {
		return nil, err
	}
	if !planned.named {
		return nil, fmt.Errorf("%w; name one, and pass no flag that silences git", ErrNothingToPush)
	}
	if err := admit(planned.sources); err != nil {
		return nil, err
	}
	// Git writes the tracking refs of such a push itself, so the lock spans the transfer.
	err = r.withRemoteRefs(func() error {
		// The hook ran on the first dry run and runs on the transfer, so none runs while others wait on the lock.
		again, err := r.planPush(args, "--no-verify")
		if err != nil {
			return err
		}
		if !slices.Equal(planned.refspecs, again.refspecs) || !slices.Equal(planned.sources, again.sources) {
			return errors.New("gitrepo: the refs of the push moved while they were checked; run it again")
		}
		_, err = r.runChecked(handPushCommand(args)...)
		return mapPlainPushError(err)
	})
	if err != nil {
		return nil, err
	}
	if len(planned.refspecs) > 0 {
		logger.Info("gitrepo: push landed", "repo", r.path, "refspecs", planned.refspecs)
	}
	return planned.refspecs, nil
}

// refuseUncheckablePushFlags returns an error when args hold a flag under which a push cannot be checked first.
func refuseUncheckablePushFlags(args []string) error {
	for i, arg := range args {
		// Git takes any unambiguous start of a long flag, and lets the later of a flag and its negation win.
		if strings.HasPrefix(arg, "--no-d") && arg != "--no-delete" {
			return fmt.Errorf("gitrepo: the check needs git's dry run, so the push takes no %s", arg)
		}
		name, value, joined := strings.Cut(arg, "=")
		if !strings.HasPrefix(name, "--recu") || !strings.HasPrefix("--recurse-submodules", name) {
			continue
		}
		if !joined && i+1 < len(args) {
			value = args[i+1]
		}
		switch value {
		case "on-demand", "only", "only-is-on-demand":
			return fmt.Errorf("gitrepo: the check reads no submodule commit, so the push takes no %s=%s; push the submodule itself", name, value)
		}
	}
	return nil
}

// handPushCommand returns the git arguments of a push with args, behind the given flags.
// No submodule is pushed unless args say otherwise.
func handPushCommand(args []string, flags ...string) []string {
	command := append([]string{"push", "--recurse-submodules=no"}, flags...)
	return append(command, args...)
}

// plannedPush is what a dry run says a push would do.
type plannedPush struct {
	// named reports that the push names a ref, one origin already holds included.
	named bool
	// refspecs are the refs the push would change, and sources what it would send.
	refspecs []string
	sources  []string
	// rejected are the refs origin would refuse, each with git's reason.
	rejected []string
}

// planPush returns what a push with args would do, its sources as object names, each naming a commit.
// flags stand ahead of args in the dry run.
func (r *Repo) planPush(args []string, flags ...string) (plannedPush, error) {
	stdout, err := r.runChecked(handPushCommand(args, append(flags, "--dry-run", "--porcelain")...)...)
	planned := parsePlannedPush(stdout)
	if err != nil {
		err = mapPlainPushError(err)
		if len(planned.rejected) > 0 {
			err = fmt.Errorf("%s: %w", strings.Join(planned.rejected, "; "), err)
		}
		return plannedPush{}, err
	}
	for i, source := range planned.sources {
		object, err := r.runChecked("rev-parse", "--verify", source)
		if err != nil {
			return plannedPush{}, fmt.Errorf("gitrepo: resolve the source %s of the push: %w", source, err)
		}
		planned.sources[i] = strings.TrimSpace(object)
		held, err := r.HasCommit(planned.sources[i])
		if err != nil {
			return plannedPush{}, err
		}
		if !held {
			return plannedPush{}, fmt.Errorf("gitrepo: the source %s names no commit, and only commits and tags of commits can be checked", source)
		}
	}
	return planned, nil
}

// parsePlannedPush parses the porcelain output of a push: a flag, a refspec and a summary per ref, split by tabs.
func parsePlannedPush(stdout string) plannedPush {
	var planned plannedPush
	for _, line := range strings.Split(stdout, "\n") {
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) != 3 {
			continue
		}
		planned.named = true
		flag, refspec, summary := fields[0], fields[1], fields[2]
		switch flag {
		case "=":
			continue
		case "!":
			planned.rejected = append(planned.rejected, refspec+" "+summary)
			continue
		}
		planned.refspecs = append(planned.refspecs, refspec)
		// A source such as :/text holds a colon of its own, and a deletion opens with the only one.
		if cut := strings.LastIndex(refspec, ":"); cut > 0 {
			planned.sources = append(planned.sources, refspec[:cut])
		}
	}
	return planned
}
