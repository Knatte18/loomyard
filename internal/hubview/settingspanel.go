// settingspanel.go implements the panel of the page hub's settings:
// a menu of the config modules, and the keys of the chosen one with their explanations, values and layers.
// Its search and its filter of the changed keys span every module.

package hubview

import (
	"embed"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
)

const (
	settingsPanelName = "settings"
	// settingsModuleParam names the chosen module; a page without it shows the common keys.
	settingsModuleParam = "settings-module"
	// settingsSearchParam holds the words a key's name or explanation must hold.
	settingsSearchParam = "settings-search"
	// settingsChangedParam keeps only the keys whose value differs from the shipped one, when it is not empty.
	settingsChangedParam = "settings-changed"
	// settingsCommonLabel labels the menu's first entry.
	settingsCommonLabel = "Common"
)

const (
	// settingTextLimit is the length in bytes past which a text shows folded.
	settingTextLimit = 240
	// settingLineLimit is the length in bytes past which a value is edited in a text area.
	settingLineLimit = 60
)

//go:embed templates/settings.html templates/inbox.html
var settingsFiles embed.FS

var settingsTemplate = parsedOnce(settingsFiles, "templates/settings.html", "templates/inbox.html")

// settingsPanel shows and sets the settings of the page's hub.
type settingsPanel struct{}

// settingsView is what the page's query asks the panel to show.
type settingsView struct {
	// module is the chosen module, empty for the common keys.
	module string
	// words are the search's words, in lower case.
	words   []string
	changed bool
}

// settingsLink is one link of the panel's menu or bar.
type settingsLink struct {
	Label   string
	Current bool
	Link    panelLink
}

// settingsGroup is the shown keys of one module.
type settingsGroup struct {
	Module string
	// Cause is why the module's config cannot be read, and empty when it reads.
	Cause string
	Rows  []settingRow
	// Adds are the commands that each add an entry to a map whose entries the operator names.
	Adds []string
}

// settingText is a text as the panel shows it.
// Full is the whole text of one too long for a line of the page, whose start Short then holds.
type settingText struct {
	Short string
	Full  string
}

// settingRow is one key as the panel shows it.
type settingRow struct {
	// Name is the key's full name, and Path its dotted path within its module.
	Name string
	Path string
	// About is empty when the row above has the same explanation.
	About settingText
	Value settingText
	// Field is the value as its form holds it.
	Field string
	// Area reports that the value is edited in a text area.
	Area     bool
	Boolean  bool
	Expanded string
	Layer    configengine.Layer
	Changed  bool
	// Shipped is nil for an entry the operator named.
	Shipped    *settingText
	Overridden bool
	Writable   bool
	// Reset labels the button that takes the layer's value away, and is empty when there is nothing to take away.
	Reset string
	// Command sets the key in a shell.
	Command string
	Status  actionStatus
}

// settingsPage is what the settings panel's template renders.
type settingsPage struct {
	Menu []settingsLink
	// Search is the search text, and SearchURL the page a new search opens.
	Search    string
	SearchURL string
	// Filters are the links that show every key or the changed ones alone.
	Filters []settingsLink
	Groups  []settingsGroup
	// Cause is why the page shows no key, and empty when it shows some.
	Cause     string
	ActionURL string
	// Writes reports that the panel draws its forms, which a dev-mode server leaves out.
	Writes bool
}

// Smallest implements Panel.
func (settingsPanel) Smallest() Size {
	return Size{Width: 6, Height: 4}
}

// Render implements Panel.
// A module whose config does not read shows why, beside the modules that do.
func (settingsPanel) Render(w io.Writer, request PanelRequest) error {
	markup, err := request.template("settings.html", settingsTemplate())
	if err != nil {
		return err
	}
	search := strings.TrimSpace(request.Query.Get(settingsSearchParam))
	view := settingsView{
		module:  request.Query.Get(settingsModuleParam),
		words:   strings.Fields(strings.ToLower(search)),
		changed: request.Query.Get(settingsChangedParam) != "",
	}
	modules := configreg.Modules()
	page := settingsPage{
		Menu:      settingsMenu(request, view, modules),
		Search:    search,
		SearchURL: filterURL(request, map[string]string{settingsModuleParam: "", settingsSearchParam: ""}),
		Filters:   settingsFilters(request, view),
		ActionURL: hubURL(request.Hub.Shortname) + "/a",
		Writes:    request.dev == nil,
	}
	for _, module := range modules {
		spec := module.Spec()
		if !view.reads(spec) {
			continue
		}
		group := settingsGroup{Module: module.Name, Adds: addCommands(view, spec)}
		settings, err := configengine.Settings(request.Hub.ConfigDirs, spec)
		if err != nil {
			group.Cause = strings.ReplaceAll(err.Error(), "\n", " ")
		}
		group.Rows = settingRows(request, view, spec, settings)
		if group.Cause != "" || len(group.Rows) > 0 {
			page.Groups = append(page.Groups, group)
		}
	}
	if len(page.Groups) == 0 {
		page.Cause = "No key matches."
		if _, found := configreg.Lookup(view.module); !found && !view.spans() {
			page.Cause = fmt.Sprintf("There is no config module %q; pick one from the menu.", view.module)
		}
	}
	return markup.Execute(w, page)
}

// spans reports whether the view looks through every module.
func (v settingsView) spans() bool {
	return v.changed || len(v.words) > 0
}

// reads reports whether the view may show a key of the module of spec.
func (v settingsView) reads(spec configengine.Spec) bool {
	switch {
	case v.spans():
		return true
	case v.module == "":
		return len(spec.HubView.Common) > 0
	}
	return v.module == spec.Name
}

// shows reports whether the view shows setting, a key of a module it reads.
func (v settingsView) shows(spec configengine.Spec, setting configengine.Setting) bool {
	if !v.spans() {
		return v.module != "" || slices.Contains(spec.HubView.Common, setting.Path)
	}
	if v.changed && !setting.Changed {
		return false
	}
	text := strings.ToLower(configengine.KeyName(spec.Name, setting.Path) + " " + setting.About)
	return !slices.ContainsFunc(v.words, func(word string) bool { return !strings.Contains(text, word) })
}

// addCommands returns, for the module of spec, the commands that add an entry to each map of operator-named entries.
// It returns none unless view shows that module alone.
func addCommands(view settingsView, spec configengine.Spec) []string {
	if view.spans() || view.module != spec.Name {
		return nil
	}
	var commands []string
	for _, path := range spec.PerNameMaps {
		commands = append(commands, settingCommand(spec, configengine.Setting{Path: path}))
	}
	return commands
}

// settingsMenu returns the menu's links: the common keys, then each module.
func settingsMenu(request PanelRequest, view settingsView, modules []configreg.Module) []settingsLink {
	link := func(label, module string) settingsLink {
		return settingsLink{
			Label: label, Current: !view.spans() && view.module == module,
			Link: linkPanel(request, settingsPanelName, map[string]string{
				settingsModuleParam: module, settingsSearchParam: "", settingsChangedParam: "",
			}),
		}
	}
	menu := []settingsLink{link(settingsCommonLabel, "")}
	for _, module := range modules {
		menu = append(menu, link(module.Name, module.Name))
	}
	return menu
}

// settingsFilters returns the links between every key and the changed ones, which keep the search.
func settingsFilters(request PanelRequest, view settingsView) []settingsLink {
	link := func(label, value string) settingsLink {
		return settingsLink{
			Label: label, Current: view.changed == (value != ""),
			Link: linkPanel(request, settingsPanelName, map[string]string{settingsChangedParam: value}),
		}
	}
	return []settingsLink{link("all", ""), link("changed in every module", "1")}
}

// settingRows returns a row for each of settings, those of the module of spec, that view shows.
func settingRows(request PanelRequest, view settingsView, spec configengine.Spec, settings []configengine.Setting) []settingRow {
	var rows []settingRow
	about := ""
	for _, setting := range settings {
		if !view.shows(spec, setting) {
			continue
		}
		row := settingRow{
			Name: configengine.KeyName(spec.Name, setting.Path), Path: setting.Path,
			Value: foldText(shownValue(setting.Value)), Field: setting.Value,
			Area:    len(setting.Value) > settingLineLimit || strings.Contains(setting.Value, "\n"),
			Boolean: setting.Boolean, Layer: setting.Layer,
			Changed: setting.Changed, Overridden: setting.Overridden, Writable: setting.Writable,
			Reset: resetLabel(setting), Command: settingCommand(spec, setting),
			Status: switchStatus(request, settingKey(spec.Name, setting.Path)),
		}
		if setting.HasMarker {
			row.Expanded = shownValue(setting.Expanded)
		}
		if setting.About != about {
			row.About = foldText(setting.About)
		}
		about = setting.About
		if setting.HasShipped {
			shipped := foldText(shownValue(setting.Shipped))
			row.Shipped = &shipped
		}
		rows = append(rows, row)
	}
	return rows
}

// shownValue returns value, or a pair of quotes for an empty one.
func shownValue(value string) string {
	if value == "" {
		return `""`
	}
	return value
}

// foldText returns text folded when it is longer than a line of the page takes.
func foldText(text string) settingText {
	if len(text) <= settingTextLimit {
		return settingText{Short: text}
	}
	short := strings.ToValidUTF8(text[:settingTextLimit], "")
	if space := strings.LastIndexAny(short, " \n"); space > 0 {
		short = short[:space]
	}
	return settingText{Short: short + " …", Full: text}
}
