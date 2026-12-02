// agent.go opens a review pair's agent through `lym shuttle open`, run as a child that returns once the session opened.

package prreview

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// OpenAgentWithShuttle opens the agent req names with `lym shuttle open` in req.Dir and returns its strand name.
// The child returns once the session's window opened, and it is waited for.
// A refusal the child prints is returned as its message.
func OpenAgentWithShuttle(req AgentRequest) (string, error) {
	exe, err := selfexec.LymBinary()
	if err != nil {
		return "", err
	}
	args := []string{"shuttle", "open", "--role", req.Role}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	for _, skill := range req.Skills {
		args = append(args, "--skill", skill)
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = req.Dir
	logger.Info("prreview: opening the review agent", "exe", exe, "args", args, "dir", req.Dir)
	out, runErr := cmd.Output()
	logger.Info("prreview: the review agent's open ended", "role", req.Role, "dir", req.Dir, "error", runErr)
	var envelope struct {
		OK    bool   `json:"ok"`
		Name  string `json:"name"`
		Error string `json:"error"`
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &envelope); err != nil {
		return "", fmt.Errorf("lym shuttle open printed no result (%v): %s", runErr, strings.TrimSpace(string(out)))
	}
	if !envelope.OK {
		return "", errors.New(envelope.Error)
	}
	return envelope.Name, nil
}
