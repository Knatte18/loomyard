// desktops.js creates the told virtual desktops in order, each at its position, and reports every desktop to the journal.
// Each line is the marker, the run id, a kind and one JSON object; the "end" line is the last.

const input = __LYM_KWINPLACE_INPUT__;

(function () {
    function report(kind, value) {
        console.log("lym-kwinplace " + input.runId + " " + kind + " " + JSON.stringify(value));
    }

    input.create.forEach(function (d) {
        // A desktop told no name takes the one Plasma gives a new desktop, so none is left nameless.
        workspace.createDesktop(d.position, d.name !== "" ? d.name : "Desktop " + (d.position + 1));
    });
    const desktops = workspace.desktops;
    for (let i = 0; i < desktops.length; i++) {
        report("desktop", { id: desktops[i].id, name: desktops[i].name, order: i });
    }
    report("end", {});
})();
