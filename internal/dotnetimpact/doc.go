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
// A changed or targeted file that declares no type or extension member gives a Whole Scope.
// TestProjects lists every test project under a directory, whatever changed.
// IsReferenced tells whether a build of some projects takes in another by a project reference.
// StringLiterals lists the string literals of one C# source.
// AddsOnlyPackageVersions tells whether a change to an MSBuild file only adds versions of packages it did not name.
//
// A test class carries `TestFixture`, `TestClass` or a test method,
// or is non-abstract and derives from a class that does.
// A record class is a class here, and a record struct is none.
// A test method carries a test attribute.
// The name of such an attribute ends in `Fact`, `Theory`, `Test`, `TestCase`, `TestCaseSource` or `TestMethod`.
// An attribute that the scanned sources derive, directly or not, from one so named is a test attribute too.
// A method so taken for a test by mistake selects a class too many.
// A test class is selected when its file is changed or targeted, or names a changed or targeted type,
// directly or through the types of other files.
// A file that names an extension method or property counts as naming the class that declares it.
// A file that names `Retry` counts as naming a class `RetryAttribute`, since an attribute list may leave out the ending.
// A `global using static` or `global using` alias that names a type counts as naming it in every file of its project.
// A file of top-level statements declares `Program`.
// A `.razor` file declares the component it is named after, and names every word it holds.
// A file whose type implements a generic interface, such as `IRequestHandler<GetPrice, int>`, passes `GetPrice` on:
// once the file is selected or changed, every file that names that type is selected too.
// The interface is told by its name, an `I` before another capital, and xUnit's fixture interfaces pass nothing on.
// An app discovers some types by scanning its assemblies, so that no source ties them to it.
// Such a type has the `ApiController` attribute or one of these bases, directly or through others:
// `ControllerBase`, `Controller`, `Hub`, `PageModel`, `AbstractValidator` or `Profile`.
// Once its file is selected or changed, every file that names `Program` is selected too, in whichever project.
// A file with `[CollectionDefinition("Db")]` counts as named by every file with `[Collection("Db")]`.
// Where one of the two takes its name from other code than a string or a `nameof`, it counts as a match.
// A selected abstract test class selects every class deriving from it.
// A class with NUnit's `SetUpFixture` in a file that would select its test classes selects those its code runs around:
// the test classes of its project in its namespace or below, and all of them when it has no namespace.
// Such a class may inherit the attribute, and an abstract one selects none that way.
// A selected class belongs to the `.csproj` in the nearest ancestor directory of its file, up to the tier's `dir`.
// It also belongs to every other whose `Compile` items take the file, its own or those of a `.projitems` file it imports.
// A `Compile` item whose files cannot be told gives a Whole Scope:
// one that leads outside the tier's `dir`, or that holds a property other than two it may open with.
// Those are `MSBuildThisFileDirectory` and `MSBuildProjectDirectory`.
// So does a project under `dir` with a `ProjectReference` that leads outside it:
// the projects there are not read, and the chain may lead back into `dir`.
// Bound: a `ProjectReference` whose path cannot be told is not taken to lead outside `dir`.
// Such a path runs through a property like `$(SolutionDir)`, or is absolute.
// The reference counts as one to every project under `dir`.
// For IsReferenced, where that would hide a project no build takes in, it counts by what follows its last property:
// `$(SolutionDir)Lib\Lib.csproj` is a reference to each project whose path ends in `Lib/Lib.csproj`.
// One that holds no property, or nothing after it, counts there too as one to every project.
//
// Each branch of an `#if` is read as if it alone were compiled, and the declarations of all of them count.
// A selected file whose branches leave different numbers of braces open runs its test projects whole.
// So does one where the branches of an `#if` leave different namespaces or types open, and another `#if` stands apart.
// Two stand apart when neither is inside the other.
// Such a file need not be selected itself.
// Its test projects also run whole when one of them compiles a set-up fixture whose file would select its test classes.
// F# and Visual Basic source is not read.
// A project of those languages that references a changed project, directly or through others, runs whole.
// So does a test project that references such a project, directly or through others.
// A test project compiles a test class, its path names tests,
// or it references the package or SDK of a test framework.
// The scenarios of a `.feature` file are tests that no C# source names.
// A `.feature` file belongs to the project in the nearest directory above it.
// That project runs whole when a file with a `[Binding]` class is changed or would be selected,
// and the project compiles that file or references one that does, directly or through others.
//
// A project may reference another as an `Analyzer`, whose build then runs that project's code, as a source generator's.
// A change to the analyzer's project, or to one it references, runs the test projects over the referencing project whole.
// Those are that project and every one that references it, directly or through others.
// A method with a `[ModuleInitializer]` or an `[AssemblyInitialize]` attribute runs before every test of its assembly.
// When its file is changed or would be selected, the test projects over the file's project run whole.
// The project of a selected class whose fixture has a name of its own, by `TestName` or its source data, runs whole:
// the runner puts that name in place of the class's, so no class term selects its tests.
//
// A source file is read as UTF-8, or as UTF-16 when it opens with the byte order mark of that encoding.
// Files under `bin`, `obj`, `.scratch`, `.git`, `_lym` and `.lym` directories are not read.
//
// A Scope that is Whole says that the run cannot be narrowed, and why.
// The empty Scope, which has no project and does not set NoTestClass, runs nothing: nothing testable changed.
// NoTestClass says something changed but no test class names it.
// Unselected names each changed file that selects no test, also when another changed file selects some.
// UnselectedUnderFilter names beside them each changed file whose tests a `dotnet test` filter expression all leaves out.
//
// A Project's TermsUnderFilter narrows its terms by a `dotnet test` filter expression.
// Test categories are read from NUnit's `Category` and `Property("Category", …)`, MSTest's `TestCategory`
// and xUnit's `Trait("Category", …)`.
// Where the source does not settle a test's name or category, the expression may select the test.
// A class that shows no test, or has a base outside the scanned sources,
// counts as having a test of unknown name and categories.
// An interface cannot be told from a class, so an interface outside those sources, named first, is such a base.
//
// ReadDiff reads the whole working tree beside its base.
// Its Diff names the test methods the working tree adds or changes, each by class and method.
// A change inside a method's string literal or comment counts.
// So does one to a member or type that `TestCaseSource`, `ValueSource`, `MemberData`, `ClassData` or `DynamicData` names.
// So does one to a member the method reaches by name, directly or through other members, such as a step it calls.
// Such a member stands in a file that declares tests.
// When the diff changes production code too, it may stand in a project that serves tests alone.
// A changed test also names the files where a type its data comes from differs from the base's.
// The parts of that type and the types it derives from count as that type.
// The Diff also tells the files that declare tests from other files.
// It names the projects that serve tests alone, as a project of shared test helpers does.
//
// Bound: a selection misses a reference that spells neither a type's name nor an extension member's.
// Such are a reflection lookup by a computed string and a `foreach` over an extension `GetEnumerator`.
// It also misses a name spelled only in a `Using` item of an MSBuild file or in an `_Imports.razor`.
// Of code that runs around tests that do not name it, these alone are followed:
// `SetUpFixture`, xUnit's collection fixtures, `ModuleInitializer` and MSTest's `AssemblyInitialize`.
// A type an app discovers in another way than those above is missed, as is a test that starts the app by another type.
// A test written in a `.razor` file is not seen.
// Only a whole run catches those.
// Bound: a non-test attribute type declared outside the scanned sources gives categories that are not seen.
// Bound: a test attribute declared outside the scanned sources under a name with another ending is not seen.
// Nor is one that makes tests through an interface alone, such as NUnit's `ITestBuilder`.
// Bound: a change to a helper in another file of a test project changes no test, since it may be the code under test.
// Nor does one to a set-up method, or to the arguments or the data source of the test's fixture.
// Nor does one to a method no test code names although its type is, as when production code calls it on a fake.
// Bound: a reference, package or `Compile` item set outside the project file is not seen.
// Such is one in a `Directory.Build.props`.
// Of the files a project imports, only a `.projitems` file is read, and only for its `Compile` items.
// Bound: NearestProject and a Diff give a file to the project above it alone, whatever other project compiles it.
package dotnetimpact
