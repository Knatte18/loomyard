// arm.js waits for KWin to add the told Konsole window and keeps the focus where it was, so the window opens in the background.
// Told a desktop, it puts the window on that desktop and output as KWin manages it, before its first frame shows.
// It unloads itself once KWin has activated the window and the focus is handed back, or once the focus guard runs out.
// It reports only that it waits, or why it does not.
// Each line is the marker, the run id, a kind and one JSON object; the "end" line is the last.
// Each line goes to the journal, and with the "end" line the whole report goes to the told report target, if any.

const input = __LYM_KWINPLACE_INPUT__;

(function () {
    // How long, in milliseconds, the focus stays guarded once the window is claimed.
    // KWin activates a window as it adds it, well within the guard,
    // and the guard ends before the placement that follows unloads the script, which counts a loaded script as a miss.
    const FOCUS_GUARD_MS = 200;

    // reported holds the lines logged so far.
    const reported = [];

    function report(kind, value) {
        const line = "lym-kwinplace " + input.runId + " " + kind + " " + JSON.stringify(value);
        console.log(line);
        reported.push(line);
        if (kind === "end" && input.report.destination !== "") {
            callDBus(input.report.destination, input.report.path, input.report.interface, input.report.method, reported.join("\n"));
        }
    }

    function unloadSelf() {
        callDBus("org.kde.KWin", "/Scripting", "org.kde.kwin.Scripting", "unloadScript", input.plugin);
    }

    // output and target stay null when no desktop is told, and the window is then moved nowhere.
    let output = null;
    let target = null;
    if (input.desktop !== "") {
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
        target = workspace.desktops.filter(function (d) {
            return d.id === input.desktop;
        })[0];
        if (!target) {
            report("no-desktop", { desktop: input.desktop });
            report("end", {});
            return;
        }
    }

    // holder is the window that holds the focus apart from the new ones, and gets it back from the claimed window.
    let holder = workspace.activeWindow;
    // known lists the windows open when the script was loaded.
    // A Konsole window outside it is a new one, which KWin may activate before it reports the window added.
    const known = workspace.windowList();
    // fresh lists the Konsole windows added since the script was loaded, none of which becomes the holder.
    const fresh = [];
    let claimed = null;
    let finished = false;

    function isKonsole(w) {
        return w.normalWindow && String(w.resourceClass) === input.resourceClass;
    }

    function finish() {
        if (finished) {
            return;
        }
        finished = true;
        workspace.windowActivated.disconnect(activated);
        workspace.windowRemoved.disconnect(removed);
        unloadSelf();
    }

    function giveFocusBack() {
        if (holder !== null && workspace.activeWindow === claimed) {
            workspace.activeWindow = holder;
        }
        finish();
    }

    function activated(w) {
        if (!w) {
            return;
        }
        if (claimed !== null && w === claimed) {
            giveFocusBack();
            return;
        }
        if (fresh.indexOf(w) < 0 && (known.indexOf(w) >= 0 || !isKonsole(w))) {
            holder = w;
        }
    }

    function removed(w) {
        if (w === holder) {
            holder = null;
        }
    }

    function claim(w) {
        if (claimed !== null || w.caption.indexOf(input.title) < 0) {
            return false;
        }
        claimed = w;
        workspace.windowAdded.disconnect(added);
        if (target !== null) {
            w.desktops = [target];
            workspace.sendClientToScreen(w, output);
        }
        if (workspace.activeWindow === w || typeof QTimer === "undefined") {
            giveFocusBack();
            return true;
        }
        const guard = new QTimer();
        guard.singleShot = true;
        guard.interval = FOCUS_GUARD_MS;
        guard.timeout.connect(finish);
        guard.start();
        return true;
    }

    // A Konsole window may take its title only after KWin adds it, so its caption is watched until it does.
    function added(w) {
        if (!isKonsole(w)) {
            return;
        }
        fresh.push(w);
        if (claim(w)) {
            return;
        }
        function retitled() {
            if (claimed !== null || claim(w)) {
                w.captionChanged.disconnect(retitled);
            }
        }
        w.captionChanged.connect(retitled);
    }

    workspace.windowAdded.connect(added);
    workspace.windowActivated.connect(activated);
    workspace.windowRemoved.connect(removed);
    report("armed", { desktop: target === null ? "" : target.id });
    report("end", {});
})();
