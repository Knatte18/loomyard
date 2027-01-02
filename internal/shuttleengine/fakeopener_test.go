// fakeopener_test.go implements the test engines that open a named session with no prompt.

package shuttleengine

import (
	"os"
)

// openerFakeEngine is a test engine with the SessionOpener capability.
// OpenLaunch records the directory and the spec it was given and returns the scripted launch or error.
type openerFakeEngine struct {
	fakeEngine

	launch    Launch
	openErr   error
	openDirs  []string
	openSpecs []OpenSpec
}

func (e *openerFakeEngine) OpenLaunch(dir string, spec OpenSpec, cfg Config) (Launch, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.openDirs = append(e.openDirs, dir)
	e.openSpecs = append(e.openSpecs, spec)
	return e.launch, e.openErr
}

var _ SessionOpener = (*openerFakeEngine)(nil)

// dirCreatingOpenerEngine is an openerFakeEngine whose OpenLaunch creates the session directory.
type dirCreatingOpenerEngine struct{ *openerFakeEngine }

func (e dirCreatingOpenerEngine) OpenLaunch(dir string, spec OpenSpec, cfg Config) (Launch, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Launch{}, err
	}
	return e.openerFakeEngine.OpenLaunch(dir, spec, cfg)
}
