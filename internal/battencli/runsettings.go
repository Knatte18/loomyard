// runsettings.go prepares the local-layer documents of a board task's run.
// It lays the task's run settings over its run profile's block for the task's recipe,
// and it marks each refusal as invalid run settings.
// It also lays a local override file that already exists over such a document, and removes local override files.

package battencli

import (
	"errors"
	"fmt"
	"os"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// removeLocalOverrides removes the local override file under anchor of each of modules.
// It returns the paths of the files that existed.
// On an error it returns the paths removed before it.
func removeLocalOverrides(anchor string, modules []string) ([]string, error) {
	var removed []string
	for _, module := range modules {
		path := configengine.LocalFile(anchor, module)
		if err := os.Remove(path); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return removed, err
		}
		removed = append(removed, path)
	}
	return removed, nil
}

// layLocalOverride returns document with the keys of module's local override file under anchor laid over it key by key.
// added holds keys that were added to the file earlier.
// Each is first taken out wherever the file still holds the same value.
// A key the file then holds wins over document's, and an open map or whole entry it holds replaces document's whole.
// nowAdded is the part of document those keys do not already hold with the same value.
// found is false, with nothing else, when module has no local file.
// A laid document the module's local rule or value checks refuse wraps battenshed.ErrInvalidRunSettings.
func layLocalOverride(anchor, module string, document []byte, added [][]byte) (laid, nowAdded []byte, found bool, err error) {
	path := configengine.LocalFile(anchor, module)
	own, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, err
	}
	registered, _ := configreg.Lookup(module)
	spec := registered.Spec()
	for _, earlier := range added {
		if own, _, err = yamlengine.Strip(earlier, own, spec.OpenMaps, spec.WholeEntries); err != nil {
			return nil, nil, false, fmt.Errorf("take the earlier run settings out of %s: %w", path, err)
		}
	}
	if nowAdded, _, err = yamlengine.Strip(own, document, spec.OpenMaps, spec.WholeEntries); err != nil {
		return nil, nil, false, fmt.Errorf("compare the run settings with %s: %w", path, err)
	}
	if laid, err = yamlengine.Merge(document, own, spec.OpenMaps, spec.WholeEntries); err != nil {
		return nil, nil, false, fmt.Errorf("lay %s over the run settings: %w", path, err)
	}
	err = configengine.ValidateLocal(spec, laid)
	if err == nil && registered.CheckValues != nil {
		err = registered.CheckValues(laid)
	}
	if err != nil {
		return nil, nil, false, fmt.Errorf("%w: %s laid over the run settings: %s", battenshed.ErrInvalidRunSettings, path, err.Error())
	}
	return laid, nowAdded, true, nil
}

// prepareRunSettings returns the local-layer document of each module for a board task's run settings.
// Each document lays the task's keys over the block its run profile holds for the task's recipe.
// An old key name in either is moved in memory before any check, and nothing is written back.
// The profile is the one the run profiles under dirs give the task:
// its own, else light for a discussed task, else its recipe's default.
// With none, the task's settings stand alone.
// A refusal wraps battenshed.ErrInvalidRunSettings.
// It covers an unknown profile, a profile with no block for the recipe, or a profiles file that does not decode.
// So is a refusal of the profile's or the task's settings.
// A profiles file that cannot be read is returned as it is.
func prepareRunSettings(dirs configengine.Dirs, settings battenshed.RunSettings) (map[string][]byte, error) {
	profiles, err := runprofile.Load(dirs)
	if errors.Is(err, configengine.ErrInvalid) {
		return nil, fmt.Errorf("%w: %s", battenshed.ErrInvalidRunSettings, err.Error())
	}
	if err != nil {
		return nil, err
	}
	recipe := settings.Recipe
	name, err := profiles.TaskProfile(settings.Profile, recipe, settings.Discussed)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", battenshed.ErrInvalidRunSettings, err.Error())
	}
	// The old names of the task's settings and the profile's block move in memory.
	// An entry or profile an older build wrote still seeds its run under the new names.
	// Nothing is written back.
	taskSettings, _, err := configreg.MoveRunSettings(settings.Settings)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", battenshed.ErrInvalidRunSettings, err.Error())
	}
	var documents map[string][]byte
	if name == "" {
		documents, err = configreg.PrepareRunSettings(taskSettings)
	} else {
		profile, lookupErr := profiles.Settings(name, recipe)
		if lookupErr != nil {
			return nil, fmt.Errorf("%w: %s", battenshed.ErrInvalidRunSettings, lookupErr.Error())
		}
		profile, _, moveErr := configreg.MoveRunSettings(profile)
		if moveErr != nil {
			return nil, fmt.Errorf("%w: run profile %q: %s", battenshed.ErrInvalidRunSettings, name, moveErr.Error())
		}
		documents, err = configreg.LayerRunSettings(name, profile, taskSettings)
	}
	var refusal *configreg.RunSettingsError
	if errors.As(err, &refusal) {
		return nil, fmt.Errorf("%w: %s", battenshed.ErrInvalidRunSettings, err.Error())
	}
	return documents, err
}
