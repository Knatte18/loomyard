# Timed gate call host

> `lym gate timed-host-rule` prints it.
> It is the rule on the `--host` value of the gate calls whose times a run compares.

Every timed call whose times are compared passes one `--host` value, since times from different hosts do not compare.
That value is `--host farm` when the hub has a farm peer whose scoper serves the package's language.
It is `--host local` only when no farm serves the package, or when the decision record names local times.

The gate's summary line of each tier run names its host, `host farm:<machine>` or `host local`,
and adds `farm-throttled` for a run placed while its farm machine was throttled.
The line also has `farm-alone` for a run that had the farm to itself from start to end.
Times compare only between tier runs whose summary lines name the same host,
the same `farm-throttled` mark and the same `farm-alone` mark.
A run whose line differs from the comparison's in any of them, such as `host local` after a farm attempt fell back,
is no figure of the comparison and is run again.
A `--host farm` call that fails because no farm is connected or expected is run again once one is,
or reported to the parent.
When the farm cannot run one side of a comparison, the comparison is reported to the parent,
and no call of it runs again on another host.
The farm cannot run a side whose `--host farm` call runs `host local` for a bar the gate names,
such as a checkout that stays on this machine or a scoper naming no farm language,
or fails for a program or package the farm lacks.
A run that still differs after one repeat is reported to the parent and not repeated again.
A repeat counts among the calls the run is allowed to make,
and one that would pass that limit is reported to the parent instead.
