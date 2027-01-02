// nugetreferences.go compares the packages a .NET project's build files reference with those its lock file names.
// It reads the files as text, so it also tells where only MSBuild knows the answer.

package farmcaller

import (
	"encoding/xml"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/netlog"
)

// The elements of a build file that name a package.
// They are a project's reference, the central version of one and a reference every project below the file takes.
const (
	packageReferenceElement       = "PackageReference"
	packageVersionElement         = "PackageVersion"
	globalPackageReferenceElement = "GlobalPackageReference"
)

// packageDownloadElement names a package that a restore fetches and that no lock file names.
const packageDownloadElement = "PackageDownload"

// itemGroupElement holds the items of a build file.
const itemGroupElement = "ItemGroup"

// conditionAttribute is the attribute under which MSBuild leaves an element out.
const conditionAttribute = "Condition"

// The types of a lock file's entries that a build file's own text decides or may decide.
const (
	directLockType            = "Direct"
	centralTransitiveLockType = "CentralTransitive"
	transitiveLockType        = "Transitive"
)

// lockAgreement is how a project's lock file fits the package references of its build files.
type lockAgreement int

const (
	// lockContradicted means the lock file lacks a referenced package or names it at another version.
	lockContradicted lockAgreement = iota
	// lockDoubtful means only MSBuild can tell, as for a reference under a condition.
	lockDoubtful
	// lockMatches means the lock file names each referenced package at its version, and no other as referenced.
	// It also has a target for each framework the build files write out.
	lockMatches
)

// packageMention is one place where a build file names a package.
type packageMention struct {
	// id is in lower case.
	id string
	// version is as written, and empty when the element gives none.
	version string
	// central tells a central version from a reference.
	central bool
	// settled means the element holds for every build of the project, whatever its properties.
	settled bool
}

// xmlElement is one element of an XML document with all it holds.
type xmlElement struct {
	XMLName    xml.Name
	Attributes []xml.Attr   `xml:",any,attr"`
	Children   []xmlElement `xml:",any"`
	Text       string       `xml:",chardata"`
}

// attribute returns the trimmed value of the attribute name, and "" when the element has none.
func (e xmlElement) attribute(name string) string {
	for _, attribute := range e.Attributes {
		if attribute.Name.Local == name {
			return strings.TrimSpace(attribute.Value)
		}
	}
	return ""
}

// metadata returns the value the element gives name, as an attribute or as an element in it.
func (e xmlElement) metadata(name string) string {
	if value := e.attribute(name); value != "" {
		return value
	}
	for _, child := range e.Children {
		if child.XMLName.Local == name {
			return strings.TrimSpace(child.Text)
		}
	}
	return ""
}

// packageMentions returns the packages that the elements below e name.
// settled tells whether e itself holds for every build.
func (e xmlElement) packageMentions(settled bool) []packageMention {
	var mentions []packageMention
	for _, child := range e.Children {
		held := settled && child.attribute(conditionAttribute) == ""
		switch child.XMLName.Local {
		case packageReferenceElement, packageVersionElement, globalPackageReferenceElement:
			mentions = append(mentions, child.ownMentions(held)...)
		case itemGroupElement:
			mentions = append(mentions, child.packageMentions(held)...)
		default:
			mentions = append(mentions, child.packageMentions(false)...)
		}
	}
	return mentions
}

// ownMentions returns the packages that e, an element that names packages, names itself.
// settled tells whether e holds for every build.
func (e xmlElement) ownMentions(settled bool) []packageMention {
	element := e.XMLName.Local
	version := e.metadata("VersionOverride")
	if version == "" {
		version = e.metadata("Version")
	}
	conditional := slices.ContainsFunc(e.Children, func(child xmlElement) bool { return child.attribute(conditionAttribute) != "" })
	var mentions []packageMention
	for _, action := range []string{"Include", "Update", "Remove"} {
		for id := range strings.SplitSeq(e.attribute(action), ";") {
			if id = strings.TrimSpace(id); id == "" {
				continue
			}
			mentions = append(mentions, packageMention{
				id: strings.ToLower(id), version: version, central: element == packageVersionElement,
				// A global reference holds only in a project that takes its versions from the central file.
				// An id that holds a property or an item list is one only MSBuild can tell.
				settled: settled && !conditional && action == "Include" && element != globalPackageReferenceElement &&
					!strings.ContainsAny(id, "$@%*"),
			})
		}
	}
	return mentions
}

// writtenFrameworks returns the target frameworks that e and the elements below it write out.
// A value that holds a property is left out.
func (e xmlElement) writtenFrameworks() []string {
	var frameworks []string
	if name := e.XMLName.Local; name == "TargetFramework" || name == "TargetFrameworks" {
		if strings.Contains(e.Text, "$") {
			return nil
		}
		for framework := range strings.SplitSeq(e.Text, ";") {
			if framework = strings.TrimSpace(framework); framework != "" {
				frameworks = append(frameworks, framework)
			}
		}
		return frameworks
	}
	for _, child := range e.Children {
		frameworks = append(frameworks, child.writtenFrameworks()...)
	}
	return frameworks
}

// holds reports whether an element named name lies below e, at any depth.
func (e xmlElement) holds(name string) bool {
	return slices.ContainsFunc(e.Children, func(child xmlElement) bool {
		return child.XMLName.Local == name || child.holds(name)
	})
}

// buildFileElements returns the root element of each build file of the project file at project, by the file's path.
func buildFileElements(project string) (map[string]xmlElement, error) {
	_, files, _, err := readProject(project)
	if err != nil {
		return nil, err
	}
	elements := make(map[string]xmlElement, len(files))
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var root xmlElement
		if err := xml.Unmarshal(data, &root); err != nil {
			return nil, fmt.Errorf("decode %s: %w", file, err)
		}
		elements[file] = root
	}
	return elements, nil
}

// namesDownload reports whether a build file of the project file at project names a package to download.
// It reports false when one of the files cannot be read.
func namesDownload(project string) bool {
	elements, err := buildFileElements(project)
	if err != nil {
		netlog.Debug("farmlisten: the package downloads of a project are not read", "project", project, "err", err)
		return false
	}
	for _, root := range elements {
		if root.holds(packageDownloadElement) {
			return true
		}
	}
	return false
}

// projectPackageMentions returns the packages that the build files of the project file at project name,
// and the target frameworks those files write out.
// The packages of a file that another one imports are not settled, since the import may stand under a condition.
func projectPackageMentions(project string) (mentions []packageMention, frameworks []string, err error) {
	elements, err := buildFileElements(project)
	if err != nil {
		return nil, nil, err
	}
	roots := rootBuildFiles(project)
	for file, root := range elements {
		mentions = append(mentions, root.packageMentions(slices.Contains(roots, file))...)
		frameworks = append(frameworks, root.writtenFrameworks()...)
	}
	return mentions, frameworks, nil
}

// settledVersion returns the one version that mentions, all of one package, give it in every build.
// It reports false when they do not tell, as for a range, a property or a package named twice.
func settledVersion(mentions []packageMention) (string, bool) {
	if len(mentions) != 1 || !mentions[0].settled {
		return "", false
	}
	version := mentions[0].version
	if version == "" || strings.ContainsAny(version, "$@%*[(,") {
		return "", false
	}
	return strings.ToLower(normalizedVersion(version)), true
}

// agreementOf returns how lock, the lock file of the project file at project, fits the project's package references.
func agreementOf(project string, lock packagesLock) lockAgreement {
	mentions, frameworks, err := projectPackageMentions(project)
	if err != nil {
		netlog.Debug("farmlisten: the package references of a project are not read", "project", project, "err", err)
		return lockDoubtful
	}
	references, centrals := map[string][]packageMention{}, map[string][]packageMention{}
	for _, mention := range mentions {
		if mention.central {
			centrals[mention.id] = append(centrals[mention.id], mention)
		} else {
			references[mention.id] = append(references[mention.id], mention)
		}
	}
	agreement := lockMatches
	for id, named := range references {
		if len(named) == 1 && named[0].settled && named[0].version == "" {
			named = centrals[id]
		}
		version, settled := settledVersion(named)
		if !settled {
			agreement = lockDoubtful
			continue
		}
		if !lock.requestsDirectly(id, version) {
			return lockContradicted
		}
	}
	if agreement == lockMatches && (lock.namesBeyond(references, centrals) || lock.lacksAny(frameworks)) {
		return lockDoubtful
	}
	return agreement
}

// lacksAny reports whether the lock file has no target for one of frameworks, each as a build file writes it.
func (l packagesLock) lacksAny(frameworks []string) bool {
	targets := slices.Collect(maps.Keys(l.Dependencies))
	return slices.ContainsFunc(frameworks, func(framework string) bool {
		return !slices.ContainsFunc(targets, func(target string) bool { return targetNames(target, framework) })
	})
}

// targetNames reports whether target, a lock file's name of a target, is the framework a build file writes.
// A lock file may write a framework's long name, and adds a version to a platform that has none.
func targetNames(target, framework string) bool {
	if name, version, long := strings.Cut(target, ",Version=v"); long {
		switch name {
		case ".NETStandard":
			target = "netstandard" + version
		case ".NETCoreApp":
			target = "netcoreapp" + version
		case ".NETFramework":
			target = "net" + strings.ReplaceAll(version, ".", "")
		}
	}
	if strings.Contains(framework, "-") {
		return strings.HasPrefix(strings.ToLower(target), strings.ToLower(framework))
	}
	return strings.EqualFold(target, framework)
}

// requestsDirectly reports whether every target framework of the lock file takes the package id as a direct one.
// version must then be the lowest each asks for.
// id and version are in lower case, and the version is normalized.
func (l packagesLock) requestsDirectly(id, version string) bool {
	requested := false
	for target, packages := range l.Dependencies {
		// An entry of a runtime, such as `net10.0/linux-x64`, holds only what differs from its framework's.
		if strings.Contains(target, "/") {
			continue
		}
		requested = false
		for name, dep := range packages {
			if dep.Type == directLockType && strings.EqualFold(name, id) {
				lowest, ok := minimumVersion(dep.Requested)
				requested = ok && strings.EqualFold(normalizedVersion(lowest), version)
			}
		}
		if !requested {
			return false
		}
	}
	return requested
}

// namesBeyond reports whether the lock file names a package in a way that references and centrals do not account for.
// Both hold the mentions of each package by its id in lower case.
// Such is a direct package no reference names, as one the SDK adds, and a version other than the central one.
func (l packagesLock) namesBeyond(references, centrals map[string][]packageMention) bool {
	for _, packages := range l.Dependencies {
		for name, dep := range packages {
			id := strings.ToLower(name)
			central, settled := settledVersion(centrals[id])
			differs := !settled || !strings.EqualFold(normalizedVersion(dep.Resolved), central)
			switch dep.Type {
			case directLockType:
				if len(references[id]) == 0 {
					return true
				}
			case centralTransitiveLockType:
				if differs {
					return true
				}
			case transitiveLockType:
				if len(centrals[id]) > 0 && differs {
					return true
				}
			}
		}
	}
	return false
}
