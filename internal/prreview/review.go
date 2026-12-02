// review.go makes a review pair over a pull request's head branch and opens the review agent in it.

package prreview

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/languageconfig"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// slugFormat is the slug of the review pair of a pull request, by its number.
const slugFormat = "pr-%d"

// agentRoleFormat is the strand role of a review pair's agent, by the pull request's number.
const agentRoleFormat = "pr-%d-review"

// Slug returns the slug of the review pair of pull request number.
func Slug(number int) string {
	return fmt.Sprintf(slugFormat, number)
}

// Request names the pull request to review and the model the agent runs under, empty for the provider's default.
type Request struct {
	Number int
	Model  string
}

// AgentRequest is the review agent to open: in Dir, under Role, loading Skills, on Model.
type AgentRequest struct {
	Dir    string
	Role   string
	Skills []string
	Model  string
}

// Deps are the GitHub reads and the agent open Review goes through.
type Deps struct {
	Heads HeadReader
	// OpenAgent opens the review agent and returns its strand name.
	OpenAgent func(AgentRequest) (string, error)
}

// Result is the review pair made and the agent opened in it.
type Result struct {
	Slug   string
	Branch string
	Path   string
	URL    string
	// Agent is the review agent's strand name, empty when its open failed.
	Agent string
	// AgentError names the failed agent open and the open to run by hand.
	AgentError string
}

// addFailure words the refusal of an add of the review pair slug over branch for a caller on the prime.
func addFailure(slug, branch string, err error) error {
	if errors.As(err, new(*fabricengine.ErrBranchExists)) {
		return fmt.Errorf("the hub already has a local branch %s, so the review pair %s cannot track origin's; delete the copy with `git branch -D %s` in the prime when it is a leftover with no unpushed commits and nothing holds it checked out, or review the pull request in the worktree that holds it",
			branch, slug, branch)
	}
	return fmt.Errorf("make the review pair %s over %s: %w", slug, branch, err)
}

// Review makes the review pair of the pull request req names from the hub of prime and opens its review agent.
// The pair's code branch tracks origin's head branch of the pull request at its tip; the add pushes nothing.
// The pair is recorded before it is made, and a failed add leaves no record.
// It refuses, before anything is made, a pull request that is closed or merged or comes from a fork,
// and a pair of the review pair's slug that already stands.
// A failed agent open returns the result with AgentError set, since the pair stands.
func Review(ctx context.Context, prime *lymcwd.Location, req Request, deps Deps) (Result, error) {
	head, err := deps.Heads.Head(ctx, req.Number)
	if err != nil {
		return Result{}, err
	}
	switch {
	case head.State != StateOpen:
		return Result{}, fmt.Errorf("pull request #%d is %s, so there is nothing to review", req.Number, head.State)
	case head.FromFork:
		source := head.Repository
		if source == "" {
			source = "a repository GitHub no longer has"
		}
		return Result{}, fmt.Errorf("pull request #%d comes from the fork %s, and only a branch origin holds is checked out; review it on GitHub at %s", req.Number, source, head.URL)
	}
	slug := Slug(req.Number)
	path := fabricengine.WorktreePath(prime, slug)
	switch _, err := os.Stat(path); {
	case err == nil:
		return Result{}, fmt.Errorf("a pair %s already stands at %s; open a review agent in it with `lym shuttle open --role %s` there, or remove it with `lym pr remove %d` and run this again",
			slug, path, fmt.Sprintf(agentRoleFormat, req.Number), req.Number)
	case !os.IsNotExist(err):
		return Result{}, fmt.Errorf("read the path %s of the review pair %s: %w", path, slug, err)
	}

	dirs := fabricengine.ConfigDirs(prime)
	agents, err := agentconfig.Load(dirs)
	if err != nil {
		return Result{}, err
	}
	language, err := languageconfig.Load(dirs)
	if err != nil {
		return Result{}, err
	}
	skills, err := agents.Skills(agentconfig.RolePRReviewer, language.Skills)
	if err != nil {
		return Result{}, err
	}
	cfg, err := fabricengine.LoadConfig(dirs)
	if err != nil {
		return Result{}, err
	}

	// The record names the pair before it stands, so a probe that finds the new pair never reports it as an orphan.
	if err := RecordPair(prime, slug, Pair{Number: req.Number, Branch: head.Branch, URL: head.URL}); err != nil {
		return Result{}, fmt.Errorf("record the review pair %s: %w", slug, err)
	}
	made, err := fabricengine.NewTopology(cfg).Add(prime, slug, fabricengine.AddOptions{OriginBranch: head.Branch})
	if err != nil {
		return Result{}, errors.Join(addFailure(slug, head.Branch, err), forgetPair(prime, slug))
	}
	result := Result{Slug: slug, Branch: made.Branch, Path: made.Path, URL: head.URL}

	pair, err := lymcwd.ResolveWorktree(made.Path)
	if err != nil {
		result.AgentError = fmt.Sprintf("the review pair does not resolve, so no agent was opened: %v", err)
		return result, nil
	}
	agent := AgentRequest{Dir: pair.AnchorPath(), Role: fmt.Sprintf(agentRoleFormat, req.Number), Skills: skills, Model: req.Model}
	result.Agent, err = deps.OpenAgent(agent)
	if err != nil {
		result.AgentError = fmt.Sprintf("the review agent did not open: %v; open it by hand with `lym shuttle open --role %s` in %s", err, agent.Role, agent.Dir)
	}
	return result, nil
}
