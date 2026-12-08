// Package dotnetimpact derives the test projects and test classes that a `lym gate test` run over a C# tier must cover.
// It serves the `dotnet` scoper, is told absolute paths and resolves no cwd.
//
// It reads C# source itself, with no compiler or language server.
// The lexer turns a file into identifier and punctuation tokens and drops everything that is not code:
// comments, `#` preprocessor lines, character literals, and the literal text of every string of any form.
// The code of every interpolated string's hole is kept as tokens, nested strings and braces included.
//
// Each source file reads into a set of its identifiers and its type declarations.
// A declaration records the type's name without type parameters, its kind, and whether it is abstract.
// It also records its namespace, its enclosing types and the first name of its base list.
// It records too whether it carries a test attribute or a member does.
// An attribute is matched in its plain, `Attribute`-suffixed and namespace-qualified spelling.
// An attribute with a target prefix such as `[assembly: …]` sets nothing.
//
// A seed is a set of changed or targeted `.cs` paths and a set of type names.
// Its type-name closure starts from the seeded types and the types declared in the seed files.
// It adds every type declared in a file whose identifiers name a type already in the set, until nothing changes.
// A test class is a class carrying `TestFixture`, `TestClass` or a test method.
// A non-abstract class is also a test class when its base, followed through the scanned sources by name, reaches one.
// A test class is selected when its file is a seed file or its file's identifiers name a type of the closure.
// A selected abstract test class selects every class deriving from it, transitively.
// Each selected non-abstract class gets the filter term `FullyQualifiedName~` and its fully qualified name.
// A nested class is joined to its outer class by `+`.
// An abstract class gets no term.
// A selected class belongs to the `.csproj` in the nearest ancestor directory of its file, up to the tier's `dir`.
// The Scope that results lists one Project per test project holding a selected class, with its sorted terms.
// A non-empty seed that selects no class sets NoTestClass, and an empty seed is the empty scope.
// The Scope is Whole, with the reason, in two cases:
// a seed file or selected class has no `.csproj` above it;
// the nearest directory holds more than one `.csproj`.
//
// A Project's TermsUnderFilter names the terms of its classes that a `dotnet test` filter expression may select.
// It reads the expression's conditions on `FullyQualifiedName`, `Name`, `ClassName`, `Category` and `TestCategory`;
// a condition on any other property may select every test.
// A class's tests are its own test methods and those it inherits through the scanned sources.
// The `partial` declarations of one class count as one class.
// A test's categories come from NUnit's `Category`, MSTest's `TestCategory` and xUnit's `Trait("Category", …)`.
// NUnit's `Property("Category", …)` gives one too.
// Those on the method count, and those on each class from the selected one up to the class declaring the method.
// A generic or parameterized class or method has a name the runner may extend, so only its start is matched.
// A test or fixture an attribute argument or a data source names, such as NUnit's `TestName`, may have any name.
// A test's categories are unknown, and a category condition may select it, in four cases:
// an attribute on it takes a non-literal argument, a data source, or a named argument about categories;
// its file holds an `#if`, whose branches the scan does not choose between;
// the scan declares a category or trait attribute type;
// or an attribute gives a category to a whole assembly or module.
// Such a type derives from a category attribute or carries `TraitDiscoverer`.
// So does one whose base list names `ITraitAttribute` or `PropertyAttribute`.
// A class that shows no test, or whose base lies outside the scanned sources, may be selected by every expression.
// The scan cannot tell an interface from a class, so a class whose first base is an interface outside them is one.
// An expression that does not parse selects every class.
// Bound: a category given by an attribute type declared outside the scanned sources is not seen.
//
// DeriveDiff and DeriveCards are the entry points.
// Both are told the worktree and the tier's `dir` relative to it.
// Both are also told a predicate over worktree-relative paths that says which are inert.
// Git runs through `gitexec.Run` only, and the package spawns nothing else.
// The scan skips `bin`, `obj`, `.scratch`, `.git`, `_lym` and `.lym` directories.
//
// DeriveDiff diffs a base to the working tree, untracked files included, and drops the inert paths first.
// A diff left with no path, empty or inert-only, is the empty scope, read before the scan.
// Otherwise the seed is the changed `.cs` files and the types both their base and working-tree versions declare,
// so a renamed or deleted type still seeds.
// It returns the Whole scope, with the reason, when:
// the base is empty or is not an ancestor of HEAD;
// a changed path, by its new or old name, is neither inert nor a `.cs` file;
// a `.csproj`, `.props`, `.targets`, `.sln`, `global.json`, `nuget.config` or `.resx` change so runs whole;
// a changed `.cs` file lies outside the `dir`;
// a changed `.cs` file declares no type in either version;
// or a git read, the scan or a source read fails.
//
// DeriveCards seeds from the targets of a plan's cards.
// It drops a seed whose file is inert and reads no git.
// It returns the Whole scope when:
// a seed names a non-inert file that is not `.cs`;
// a seed names a `.cs` file outside the `dir` or absent from the working tree with no types;
// a seed is neither a file nor a type;
// or the scan fails.
// An empty seed list, and seeds all dropped as inert, are the empty scope.
//
// The package also names the test methods a diff adds or changes, each by class and method, in ChangedTests.
// It compares each method's source text, from its first attribute list to the end of its body.
// The comparison reads raw text, so a change inside a string literal or a comment counts.
//
// The empty scope, which has no project and does not set NoTestClass, runs nothing: nothing testable changed.
// NoTestClass says something changed but no test class names it.
// A cancelled ctx is the one error, checked before each git read.
//
// Bound: the closure misses only references that never spell a type's name.
// A reflection lookup by a computed string is one, and the whole gates catch those.
package dotnetimpact
