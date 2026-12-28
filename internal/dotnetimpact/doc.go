// Package dotnetimpact derives the test projects and test classes that a test run over a C# tier must cover.
// It reads C# source itself and needs no compiler or language server.
// It takes absolute paths and resolves no cwd.
//
// DeriveDiff and DeriveCards derive a Scope.
// Both take the worktree, the tier's `dir` relative to it, and a predicate that says which worktree-relative paths are inert.
// DeriveDiff starts from the changes between a base and the working tree, untracked files included:
// the changed `.cs` files and the types their base and working-tree versions declare,
// so a renamed or deleted type counts too.
// DeriveCards starts from the files and types that a plan's cards target.
// Neither counts an inert path.
//
// A test class carries `TestFixture`, `TestClass` or a test method,
// or is non-abstract and derives from a class that does.
// It is selected when its file is changed or targeted, or names a changed or targeted type,
// directly or through the types of other files.
// A file that names an extension method or property counts as naming the class that declares it.
// A selected abstract test class selects every class deriving from it.
// A selected class belongs to the `.csproj` in the nearest ancestor directory of its file, up to the tier's `dir`.
// Files under `bin`, `obj`, `.scratch`, `.git`, `_lym` and `.lym` directories are not read.
//
// A Scope that is Whole says that the run cannot be narrowed, and why.
// The empty Scope, which has no project and does not set NoTestClass, runs nothing: nothing testable changed.
// NoTestClass says something changed but no test class names it.
//
// A Project's TermsUnderFilter narrows its terms by a `dotnet test` filter expression.
// Test categories are read from NUnit's `Category` and `Property("Category", …)`, MSTest's `TestCategory`
// and xUnit's `Trait("Category", …)`.
// Where the source does not settle a test's name or category, the expression may select the test.
// A class that shows no test, or has a base outside the scanned sources,
// counts as having a test of unknown name and categories.
// An interface cannot be told from a class, so an interface outside those sources, named first, is such a base.
//
// ChangedTests names the test methods a diff adds or changes, each by class and method.
// A change inside a method's string literal or comment counts.
//
// Bound: a selection misses only references that spell neither a type's name nor an extension member's.
// Such are a reflection lookup by a computed string and a `foreach` over an extension `GetEnumerator`.
// Only a whole run catches those.
// Bound: a category given by an attribute type declared outside the scanned sources is not seen.
package dotnetimpact
