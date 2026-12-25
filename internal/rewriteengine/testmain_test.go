// testmain_test.go holds the entry point of the package's tests.

package rewriteengine_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) { os.Exit(testmain.Main(m)) }
