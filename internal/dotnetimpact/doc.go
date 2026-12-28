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
// A test method carries a test attribute.
// The name of such an attribute ends in `Fact`, `Theory`, `Test`, `TestCase`, `TestCaseSource` or `TestMethod`.
// An attribute that the scanned sources derive, directly or not, from one so named is a test attribute too.
// A method so taken for a test by mistake selects a class too many.
// A test class is selected when its file is changed or targeted, or names a changed or targeted type,
// directly or through the types of other files.
// A file that names an extension method or property counts as naming the class that declares it.
// A file that names `Retry` counts as naming a class `RetryAttribute`, since an attribute list may leave out the ending.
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
// TestAttributeFiles reads the files that declare test attributes, which ChangedTests needs beside the changed ones.
//
// Bound: a selection misses only references that spell neither a type's name nor an extension member's.
// Such are a reflection lookup by a computed string and a `foreach` over an extension `GetEnumerator`.
// Only a whole run catches those.
// Bound: a non-test attribute type declared outside the scanned sources gives categories that are not seen.
// Bound: a test attribute declared outside the scanned sources under a name with another ending is not seen.
// Nor is one that makes tests through an interface alone, such as NUnit's `ITestBuilder`.
package dotnetimpact
