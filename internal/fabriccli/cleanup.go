// cleanup.go implements the body of `lym fabric cleanup`:
// the sweep of orphaned weft branches, the sweep of task branches on the warp origin `--remote` adds, and their envelope.

package fabriccli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pairteardown"
)

// runCleanupWithFlags executes the cleanup logic with the resolved apply, force, and remote flags.
func runCleanupWithFlags(ctx context.Context, out io.Writer, apply, force, remote bool) int {
	// Nothing has been mutated yet at cwd/location resolution: a bare output.Err carries no record.
	_, l, err := resolveWarpLocation(ctx)
	if err != nil {
		return output.Err(out, err.Error())
	}

	cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(l))
	if err != nil {
		return output.Err(out, err.Error())
	}

	top := fabricengine.NewTopology(cfg)
	seams := pairteardown.HubSeamOptions(l)
	top.SetRunOwnerReader(pairteardown.OwnerReader(seams.Machine, func(_, slug string) (string, error) { return seams.ParentOf(slug) }))

	r, err := top.Cleanup(l, apply, force, remote)
	if err != nil {
		return errWithRecord(out, r.Mutated(), err)
	}

	// fields, not CleanupResult, is what marshals: the map names remote_skipped_reason,
	// so it reaches the envelope whatever the struct's omitempty tag says.
	fields := map[string]any{
		"entries":               r.Entries,
		"remote_skipped_reason": r.RemoteSkippedReason,
	}

	// The origin task-branch sweep runs after the weft sweep and folds its record into the one envelope record.
	// The open-PR set is fetched here, since fabricengine imports no GitHub client.
	rec := r.Mutations
	var warpFailedBranches []string
	var warpAttempted int
	if remote {
		fields["origin_only_skipped_reason"] = r.OriginOnlySkippedReason
		warp, warpErr := sweepRemoteTaskBranches(ctx, top, l, apply)
		rec = fabriclayout.MutationsOf(append(rec.Entries(), warp.Mutations.Entries()...))
		if warpErr != nil {
			return errWithRecordFields(out, rec, warpErr, fields)
		}
		fields["warp_entries"] = warp.Entries
		fields["warp_skipped_reason"] = warp.SkippedReason
		// The listing only reports, so its failure is named in the envelope and never fails a verb whose deletions have run.
		plainTags, plainErr := fabricengine.PlainArchiveTagsOnOrigin(l)
		if plainErr != nil {
			fields["plain_archive_tags_error"] = plainErr.Error()
		} else {
			fields["plain_archive_tags"] = plainTags
		}
		for _, entry := range warp.Entries {
			if entry.Error != "" {
				warpFailedBranches = append(warpFailedBranches, entry.Branch)
			}
			if entry.Error != "" || entry.Deleted {
				warpAttempted++
			}
		}
	}

	// Error is always a genuine failure here, never a designed refusal:
	// cleanup sets no Error on a protected or unmanaged entry.
	// A prune Error, by contrast, can explain a designed refusal.
	var localFailedBranches, remoteFailedBranches []string
	var attemptedLocal, attempted int
	for _, entry := range r.Entries {
		if entry.Error != "" {
			localFailedBranches = append(localFailedBranches, entry.Branch)
		}
		if entry.Error != "" || entry.Deleted {
			attemptedLocal++
		}
		if entry.RemoteError != "" {
			remoteFailedBranches = append(remoteFailedBranches, entry.Branch)
		}
		// A branch only origin holds has no local delete, so its failed remote delete is counted by the failure.
		if entry.Deleted || entry.RemoteDeleted || entry.RemoteError != "" {
			attempted++
		}
	}

	var synthesised error
	switch {
	case len(localFailedBranches) > 0 && len(remoteFailedBranches) > 0:
		localErr := fmt.Errorf(
			"branch deletion failed for %d of %d orphan branches (%s); each branch's reason is in entries[].error",
			len(localFailedBranches), attemptedLocal, strings.Join(localFailedBranches, ", "))
		remoteErr := fmt.Errorf(
			"remote branch deletion failed for %d of %d orphan branches (%s); each branch's reason is in entries[].remote_error",
			len(remoteFailedBranches), attempted, strings.Join(remoteFailedBranches, ", "))
		synthesised = fmt.Errorf("%v; additionally, %v", localErr, remoteErr)
	case len(localFailedBranches) > 0:
		synthesised = fmt.Errorf(
			"branch deletion failed for %d of %d orphan branches (%s); each branch's reason is in entries[].error",
			len(localFailedBranches), attemptedLocal, strings.Join(localFailedBranches, ", "))
	case len(remoteFailedBranches) > 0:
		synthesised = fmt.Errorf(
			"remote branch deletion failed for %d of %d orphan branches (%s); each branch's reason is in entries[].remote_error",
			len(remoteFailedBranches), attempted, strings.Join(remoteFailedBranches, ", "))
	}

	if len(warpFailedBranches) > 0 {
		warpErr := fmt.Errorf(
			"task branch deletion on origin failed for %d of %d task branches (%s); each branch's reason is in warp_entries[].error",
			len(warpFailedBranches), warpAttempted, strings.Join(warpFailedBranches, ", "))
		if synthesised != nil {
			synthesised = fmt.Errorf("%v; additionally, %v", synthesised, warpErr)
		} else {
			synthesised = warpErr
		}
	}

	if synthesised != nil {
		return errWithRecordFields(out, rec, synthesised, fields)
	}
	return okWithRecord(out, rec, fields)
}

// sweepRemoteTaskBranches runs the origin task-branch sweep with the open pull request set fetched from GitHub.
// The sweep also asks GitHub for the merged pull request of a branch that otherwise reads as not landed.
// When the set cannot be established, it skips the sweep and names the cause in SkippedReason.
// Such a skip fails toward keeping every task branch, and the returned entries are an empty array, never nil.
func sweepRemoteTaskBranches(ctx context.Context, top *fabricengine.Topology, l *lymcwd.Location, apply bool) (fabriclayout.RemoteWarpCleanupResult, error) {
	skipped := func(reason string) fabriclayout.RemoteWarpCleanupResult {
		return fabriclayout.RemoteWarpCleanupResult{Entries: []fabriclayout.RemoteWarpBranchEntry{}, SkippedReason: reason}
	}

	remoteURL, err := gitrepo.New(l.WorktreePath()).RemoteURL("origin")
	if err != nil {
		return skipped(fmt.Sprintf("task branches on origin were kept: the warp repo has no origin remote: %v", err)), nil
	}
	heads, err := listOpenPRHeads(ctx, remoteURL)
	if err != nil {
		return skipped(fmt.Sprintf("task branches on origin were kept: the open pull requests could not be listed: %v", err)), nil
	}
	return top.CleanupRemoteWarp(l, apply, heads, func(branch, tip string) (int, error) {
		return findMergedPR(ctx, remoteURL, branch, tip)
	})
}
