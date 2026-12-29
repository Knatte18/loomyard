// fixture_test.go holds the Python tree and expectations the derivation tests of every tier share.

package pythonimpact

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/importimpact"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// treeDir is the tier directory the shared tree sits under.
const treeDir = "app"

// pyTree returns a small Python project under treeDir, with a src-layout package, a flat-layout pair and a tests tree.
// It also holds tool output the derivation must ignore, and files outside the tier directory.
func pyTree() map[string]string {
	return map[string]string{
		"app/pyproject.toml":                        "[project]\nname = \"shapes\"\n",
		"app/uv.lock":                               "version = 1\n",
		"app/__init__.py":                           "",
		"app/test_star.py":                          "from . import *\n",
		"app/src/shapes/__init__.py":                "",
		"app/src/shapes/util.py":                    "X = 1\n",
		"app/src/shapes/circle.py":                  "import math\nfrom shapes import util\n\nclass Circle:\n    pass\n",
		"app/src/shapes/square.py":                  "def side():\n    from .util import X\n    return X\n",
		"app/src/shapes/area.py":                    "from typing import TYPE_CHECKING\n\nif TYPE_CHECKING:\n    from shapes.circle import Circle\n",
		"app/src/shapes/lonely.py":                  "Y = 2\n",
		"app/src/shapes/label.py":                   "Z = 3\n",
		"app/src/shapes/cone.py":                    "H = 4\n",
		"app/src/solids/__init__.py":                "__all__ = [\"cube\"]\n__all__.extend([\"prism\"])\n",
		"app/src/solids/cube.py":                    "E = 5\n",
		"app/src/solids/prism.py":                   "F = 6\n",
		"app/fixtures/db.py":                        "def db():\n    pass\n",
		"app/tests/conftest.py":                     "pytest_plugins = [\n    \"fixtures.db\",\n]\n",
		"app/tests/test_circle.py":                  "from shapes.circle import Circle\n",
		"app/tests/test_area.py":                    "import shapes.area as area\n",
		"app/tests/test_square.py":                  "from shapes import square\n",
		"app/tests/test_format.py":                  "a = f\"{name:'^10}\"\nb = f\"{name:'^{width}}\"\nimport shapes.label\n",
		"app/tests/test_gone.py":                    "from shapes.gone import G\n",
		"app/tests/test_strings.py":                 "s = 'import shapes.util'\n# from shapes import util\nt = f\"{'import shapes.util'}\"\n\"\"\"\nimport shapes.util\n\"\"\"\n",
		"app/tests/unit/plain_test.py":              "def test_plain():\n    pass\n",
		"app/flat/calc.py":                          "def add(a, b):\n    return a + b\n",
		"app/flat/test_calc.py":                     "import calc\n",
		"app/flat/test_dotted.py":                   "from app.flat.calc import add\n",
		"app/flat/test_lazy.py":                     "lazy import shapes.cone\n",
		"app/flat/test_lazy_from.py":                "lazy from shapes.cone import H\n",
		"app/flat/test_solids.py":                   "from solids import *\n",
		"app/.venv/lib/test_venv.py":                "import shapes.circle\n",
		"app/env/pyvenv.cfg":                        "home = /usr/bin\n",
		"app/env/lib/test_env.py":                   "import shapes.circle\n",
		"app/src/shapes/__pycache__/test_cached.py": "import shapes.circle\n",
		"outside.py":                                "import shapes\n",
		"docs/readme.md":                            "docs\n",
	}
}

// circleTests are the test files a change to the circle module selects:
// test_circle imports it, and test_area imports a module that imports it under TYPE_CHECKING.
var circleTests = []string{"tests/test_area.py", "tests/test_circle.py"}

// conftestTests are the test files a change reaching tests/conftest.py selects: every test file below tests/.
var conftestTests = []string{
	"tests/test_area.py", "tests/test_circle.py", "tests/test_format.py", "tests/test_gone.py",
	"tests/test_square.py", "tests/test_strings.py", "tests/unit/plain_test.py",
}

// isMarkdown reports whether rel is a Markdown file, which the tests treat as inert.
func isMarkdown(rel string) bool {
	return strings.HasSuffix(rel, ".md")
}

// pythonRow is the shipped python row.
var pythonRow, _ = langtable.Shipped().Lookup("python")

// noneTracked is the listing of a worktree with no tracked file.
func noneTracked() (map[string]bool, error) {
	return nil, nil
}

// deriveChanges derives the Scope of changed paths over the files of worktree, with Python's reader and without git.
func deriveChanges(worktree, dir string, changed []string, row langtable.Row, inert func(rel string) bool) Scope {
	return importimpact.DeriveChanges(worktree, dir, changed, noneTracked, row, Reader{}, inert)
}
