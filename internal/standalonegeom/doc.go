// Package standalonegeom builds engine geometry structs from told strings alone.
// It never resolves cwd and never reads the environment.
//
// It never calls standalonestate.Derive.
// The caller derives the standalone state directory and hash8 once, at the CLI argument boundary,
// and passes both down as plain strings.
// Derive reads the live LYM_STATE_HOME, XDG_STATE_HOME, HOME and LOCALAPPDATA,
// so a builder that called it would resolve <state> to the operator's real home directory in every test that touched it.
//
// A builder is a pure function of its told arguments plus the filesystem's own shape:
// ReedGeometry resolves the symlinks along the told absolute target, as standalonestate.Normalize does.
// The tmux session name's readable half and the socket key's hash must name the same directory.
// Only Derive's normalization rule makes them agree.
// A told path that does not exist on disk normalizes to itself.
//
// This package is not a leaf: it imports reedengine and burlerengine.
// It must not be added to the leaf-enforcement allowlists of internal/buildinfo or internal/standalonestate.
//
// ReedGeometry and BurlerGeometry convert a told target, stateDir and (for reed) hash8.
// StencilsDir, LogsDir and SpecsDir convert a told stateDir alone into the standalone directory paths.
// PauseGeometry converts a told stateDir alone into the pauserecord.Geometry of the standalone pause record.
// That geometry carries an empty slug.
package standalonegeom
