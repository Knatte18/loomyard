// apply.js moves the told windows to a desktop of the tiling output, snaps the told windows into the tiles that stand there
// and reports the result.
// Told to keep the active window, it leaves the window that holds the focus where it is.
// It never splits, removes or resizes a tile.
// Each line is the marker, the run id, a kind and one JSON object; the "end" line is the last.
// Each line goes to the journal, and with the "end" line the whole report goes to the told report target, if any.

const input = __LYM_KWINPLACE_INPUT__;

(function () {
    // workspace.clientArea's option for the area windows are placed in, which leaves out panels.
    const PLACEMENT_AREA = 0;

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

    function rectOf(r) {
        return { x: r.x, y: r.y, width: r.width, height: r.height };
    }

    function readingOrder(a, b) {
        const ga = a.absoluteGeometry;
        const gb = b.absoluteGeometry;
        if (Math.abs(ga.y - gb.y) > 1) {
            return ga.y - gb.y;
        }
        return ga.x - gb.x;
    }

    function everyTile(root) {
        let tiles = [root];
        for (let i = 0; i < root.tiles.length; i++) {
            tiles = tiles.concat(everyTile(root.tiles[i]));
        }
        return tiles;
    }

    // The leaves in reading order; a root tile that is not split is its desktop's one tile.
    function tilesOf(root) {
        if (root.tiles.length === 0) {
            return [root];
        }
        return everyTile(root).filter(function (tile) {
            return tile.tiles.length === 0;
        }).sort(readingOrder);
    }

    function idsIn(tile) {
        const ids = [];
        for (let i = 0; i < tile.windows.length; i++) {
            ids.push(String(tile.windows[i].internalId));
        }
        return ids;
    }

    function tileOf(tile) {
        return { absoluteGeometry: rectOf(tile.absoluteGeometry), padding: tile.padding, windows: idsIn(tile) };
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

    const byId = {};
    workspace.windowList().forEach(function (w) {
        byId[String(w.internalId)] = w;
    });

    // KWin gives the focus to another window when the one that holds it leaves the desktop in view.
    const active = workspace.activeWindow;
    if (input.keepActive && active) {
        delete byId[String(active.internalId)];
    }

    input.moved.forEach(function (id) {
        const w = byId[id];
        if (w) {
            w.desktops = [target];
            workspace.sendClientToScreen(w, output);
        }
    });

    const root = workspace.rootTile(output, target);
    const tiles = tilesOf(root);
    input.snaps.forEach(function (snap) {
        const w = byId[snap.window];
        if (w && snap.tile >= 0 && snap.tile < tiles.length) {
            tiles[snap.tile].manage(w);
        }
    });

    // Tiles fill the whole output, a panel included. A window stays in its tile all the same,
    // since KWin keeps a tiled window above the panel and ignores a size set on a released one.
    report("area", rectOf(workspace.clientArea(PLACEMENT_AREA, output, target)));
    report("tiles", { desktop: target.id, tiles: tiles.map(tileOf) });

    const held = {};
    workspace.desktops.forEach(function (d) {
        everyTile(workspace.rootTile(output, d)).forEach(function (tile) {
            idsIn(tile).forEach(function (id) {
                held[id] = true;
            });
        });
    });
    workspace.windowList().forEach(function (w) {
        if (!w.normalWindow) {
            return;
        }
        const id = String(w.internalId);
        let zone = -1;
        for (let i = 0; i < tiles.length; i++) {
            if (idsIn(tiles[i]).indexOf(id) >= 0) {
                zone = i;
            }
        }
        report("window", {
            internalId: id,
            desktops: w.desktops.map(function (d) {
                return d.id;
            }),
            output: w.output ? w.output.name : "",
            zone: zone,
            tiled: held[id] === true,
            frameGeometry: rectOf(w.frameGeometry)
        });
    });
    report("end", {});
})();
