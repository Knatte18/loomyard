// skills.go tells which languages a set of paths holds and which of a hub's skills serve them.

package langtable

import "slices"

// LanguagesOf returns the names of the rows that one of paths is a code or build configuration file of, in table order.
// Each path is slash-separated and repository-relative.
func (t Table) LanguagesOf(paths []string) []string {
	var names []string
	for _, row := range t.rows {
		if slices.ContainsFunc(paths, func(p string) bool { return row.IsCodeFile(p) || row.IsBuildConfig(p) }) {
			names = append(names, row.Name)
		}
	}
	return names
}

// SkillsOf returns skills, in order, without those that only rows other than languages name.
// A skill no row names is kept.
// Every skill is kept when none of them is a skill of one of languages.
func (t Table) SkillsOf(skills, languages []string) []string {
	var named, served []string
	for _, row := range t.rows {
		named = append(named, row.Session.Skills...)
		if slices.Contains(languages, row.Name) {
			served = append(served, row.Session.Skills...)
		}
	}
	serves := func(skill string) bool { return slices.Contains(served, skill) }
	if !slices.ContainsFunc(skills, serves) {
		return skills
	}
	var kept []string
	for _, skill := range skills {
		if serves(skill) || !slices.Contains(named, skill) {
			kept = append(kept, skill)
		}
	}
	return kept
}
