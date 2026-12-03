# NuGet folder feed of the farm's .NET fixture

The packages a restore of the C# fixture in `farmdotnet_integration_linux_test.go` reads, with no network.

- `Fixture.Greeting` 1.0.0 depends on `Fixture.Words` 1.0.0.
  It adds one source file, `Greeting.cs`, to the project that references it.
- `Fixture.Words` 1.0.0 holds its nuspec alone.
- `Fixture.Numbers` 1.0.0 adds one source file, `Numbers.cs`, to the project that references it.

Each `.nupkg` is a zip of its nuspec and a `[Content_Types].xml`, which `unzip -l` lists.
`Fixture.Greeting` and `Fixture.Numbers` also hold their `contentFiles/cs/any/` source file.
