// launchskills.go resolves the skills a started session loads.

package shuttleengine

import "fmt"

// SetSkillFilter sets the function that narrows the skills a spec with a ConfigRole adds to its role's own.
// Each start calls it anew, and the role's own skills never pass through it.
// A nil filter, the default, keeps every skill.
func (r *Runner) SetSkillFilter(filter func(skills []string) []string) {
	r.skillFilter = filter
}

// HasSkillFilter reports whether the runner was told how to narrow skills.
func (r *Runner) HasSkillFilter() bool {
	return r.skillFilter != nil
}

// launchSkills returns the skills a session of spec loads on engine, in order.
func (r *Runner) launchSkills(spec Spec, engine Engine) ([]string, error) {
	skills := spec.Skills
	if spec.ConfigRole != "" {
		if r.skillFilter != nil && len(skills) > 0 {
			skills = r.skillFilter(skills)
		}
		var err error
		if skills, err = r.cfg.Agents.Skills(spec.ConfigRole, skills); err != nil {
			return nil, fmt.Errorf("shuttle: %w", err)
		}
	}
	if len(skills) > 0 {
		if _, err := r.skillLoader(engine); err != nil {
			return nil, fmt.Errorf("shuttle: spec names skills %v: %w", skills, err)
		}
	}
	return skills, nil
}
