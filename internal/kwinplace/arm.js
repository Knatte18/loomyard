// arm.js waits for KWin to add the told Konsole window, puts it on the told desktop and output as KWin manages it,
// before its first frame shows, and then unloads itself.
// It reports to the journal only that it waits, or why it does not.
// Each line is the marker, the run id, a kind and one JSON object; the "end" line is the last.

const input = __LYM_KWINPLACE_INPUT__;

(function () {
    function report(kind, value) {
        console.log("lym-kwinplace " + input.runId + " " + kind + " " + JSON.stringify(value));
    }

    function unloadSelf() {
        callDBus("org.kde.KWin", "/Scripting", "org.kde.kwin.Scripting", "unloadScript", input.plugin);
    }

    let output = null;
    for (let i = 0; i < workspace.screens.length; i++) {
        if (workspace.screens[i].name === input.tilingOutput) {
            output = workspace.screens[i];
        }
    }
    if (output === null) {
        report("no-output", { output: input.tilingOutput });
        report("end", {});
        return;
    }
    const target = workspace.desktops.filter(function (d) {
        return d.id === input.desktop;
    })[0];
    if (!target) {
        report("no-desktop", { desktop: input.desktop });
        report("end", {});
        return;
    }

    function isKonsole(w) {
        return w.normalWindow && String(w.resourceClass) === input.resourceClass;
    }

    function claim(w) {
        if (w.caption.indexOf(input.title) < 0) {
            return false;
        }
        workspace.windowAdded.disconnect(added);
        w.desktops = [target];
        workspace.sendClientToScreen(w, output);
        unloadSelf();
        return true;
    }

    // A Konsole window may take its title only after KWin adds it, so its caption is watched until it does.
    function added(w) {
        if (!isKonsole(w) || claim(w)) {
            return;
        }
        function retitled() {
            if (claim(w)) {
                w.captionChanged.disconnect(retitled);
            }
        }
        w.captionChanged.connect(retitled);
    }

    workspace.windowAdded.connect(added);
    report("armed", { desktop: target.id });
    report("end", {});
})();
