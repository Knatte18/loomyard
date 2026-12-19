// pages.go serves the pages of one hub: the lookup of the hub a URL names, its layout frame, stylesheet and panels.

package hubview

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/viewconfig"
)

//go:embed templates/frame.html templates/auth.html templates/refusal.html templates/record.html
var pageFiles embed.FS

var pageTemplates = parsedOnce(pageFiles, "templates/*.html")

// parsedOnce returns the parse of the patterns of files as a set the first call makes and every later call returns.
// A process that renders no page so never parses a template, and holds none of them.
func parsedOnce(files fs.FS, patterns ...string) func() *template.Template {
	return sync.OnceValue(func() *template.Template { return template.Must(template.ParseFS(files, patterns...)) })
}

// The parameters of a panel's route that describe its tile; every other one is the page's own.
const (
	panelLayoutParam = "l"
	panelWidthParam  = "w"
	panelHeightParam = "h"
)

// refusalPage is a page that says why the one asked for cannot be shown.
type refusalPage struct {
	Title string
	Lines []string
	// Hubs links to the other hubs, on the refusal of one hub.
	Hubs []pageLink
	// DevEvery is how many seconds apart a dev-mode page asks whether its files changed, 0 outside dev mode.
	DevEvery int
}

// devEvery is the DevEvery of a dev-mode server's pages.
const devEvery = int(panelRefresh / time.Second)

// framePage is the page of one layout: its links, the hub's header and the tiles that load their panels.
type framePage struct {
	Hub        string
	Layout     string
	Stylesheet string
	Trigger    string
	// HeaderURL loads the hub's header.
	HeaderURL string
	Tabs      []pageLink
	Hubs      []pageLink
	// Refused holds one line for each layout of the hub that has no tab because its name is refused.
	Refused []string
	Tiles   []frameTile
	// DevEvery is how many seconds apart a dev-mode page asks whether its files changed, 0 outside dev mode.
	DevEvery int
}

// pageLink is one link of the header, to a layout of the page's hub or to another hub.
type pageLink struct {
	Label string
	URL   string
	// Path tells apart two hubs of one label, and is empty otherwise.
	Path    string
	Current bool
}

// frameTile is one tile of a frame, which loads its panel from URL.
type frameTile struct {
	Index int
	URL   string
}

// hubURL returns the URL of the hub that reads shortname.
func hubURL(shortname string) string {
	return "/h/" + url.PathEscape(shortname)
}

// layoutURL returns the URL of a layout's page of the hub that reads shortname.
func layoutURL(shortname string, layout viewconfig.Layout) string {
	return layoutPageURL(shortname, layoutSegment(layout))
}

// layoutPageURL returns the URL of the page served under a layout's segment, of the hub that reads shortname.
func layoutPageURL(shortname, segment string) string {
	return hubURL(shortname) + "/l/" + url.PathEscape(segment)
}

// filterURL returns the URL of the request's page with each parameter of set given its value, an empty value removing it.
// The page's other parameters stay, so a link of one panel keeps the filters of every other.
func filterURL(request PanelRequest, set map[string]string) string {
	query := url.Values{}
	maps.Copy(query, request.Query)
	for param, value := range set {
		if value == "" {
			query.Del(param)
		} else {
			query.Set(param, value)
		}
	}
	page := layoutPageURL(request.Hub.Shortname, request.Layout)
	if encoded := query.Encode(); encoded != "" {
		return page + "?" + encoded
	}
	return page
}

// writePage answers status with the page that the template of the given name renders from data.
// The template is the embedded one, or in dev mode the one of dev's directory.
func writePage(w http.ResponseWriter, dev *devFiles, status int, name string, data any) {
	templates, err := dev.parse(name, pageTemplates())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeFragment(w, status, templates, name, data)
}

// writeRefusal answers status with the refusal page, which in dev mode says so and reloads as every page there does.
func writeRefusal(w http.ResponseWriter, dev *devFiles, status int, page refusalPage) {
	if dev != nil {
		page.DevEvery = devEvery
	}
	writePage(w, dev, status, "refusal.html", page)
}

// writeHTML answers status with markup.
func writeHTML(w http.ResponseWriter, status int, markup []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	// A failed write means the client went away, which the server cannot act on.
	_, _ = w.Write(markup)
}

// serveRoot redirects to the first hub that reads, or lists why none does.
func (s *Server) serveRoot(w http.ResponseWriter, r *http.Request) {
	var causes []string
	for _, hub := range s.cfg.ListHubs(s.handed()) {
		if hub.Shortname != "" && hub.Cause == "" {
			http.Redirect(w, r, hubURL(hub.Shortname), http.StatusFound)
			return
		}
		if hub.Cause != "" {
			causes = append(causes, strings.TrimSpace(hub.Path+" "+hub.Cause))
		}
	}
	writeRefusal(w, s.dev, http.StatusOK, refusalPage{
		Title: "No hub to show",
		Lines: append(causes, "Way forward: run `lym view open` from a hub's worktree."),
	})
}

// lookupHub returns the hub the request's URL names, along with every hub of the machine.
// It reports false after answering the request itself:
// no hub reads the shortname, several do, or the one that does cannot be read.
func (s *Server) lookupHub(w http.ResponseWriter, r *http.Request) (Hub, []Hub, bool) {
	shortname := r.PathValue("shortname")
	hubs := s.cfg.ListHubs(s.handed())
	var named []Hub
	for _, hub := range hubs {
		if hub.Shortname == shortname {
			named = append(named, hub)
		}
	}
	switch {
	case len(named) == 0:
		http.Error(w, fmt.Sprintf("no hub of this machine reads the shortname %q; open / for the hubs", shortname),
			http.StatusNotFound)
	case len(named) > 1:
		lines := []string{fmt.Sprintf("%d hubs on this machine read the shortname %q:", len(named), shortname)}
		for _, hub := range named {
			lines = append(lines, hub.Path)
		}
		writeRefusal(w, s.dev, http.StatusConflict, refusalPage{
			Title: "Two hubs of one shortname",
			Lines: append(lines, "Way forward: keep the hub in use and delete or move the directory of each other hub from a shell; "+
				"no lym verb removes a hub or changes a recorded shortname."),
			Hubs: otherHubLinks(hubs, shortname),
		})
	case named[0].Cause != "":
		writeRefusal(w, s.dev, http.StatusUnprocessableEntity, refusalPage{
			Title: "The hub " + shortname + " cannot be read",
			Lines: []string{named[0].Cause, "Way forward: clear this cause in " + named[0].Path + ", then reload."},
			Hubs:  otherHubLinks(hubs, shortname),
		})
	default:
		return named[0], hubs, true
	}
	return Hub{}, nil, false
}

// loadLayouts returns the layouts of hub, one of hubs, read as they stand now.
// In dev mode they are those of dev's directory, whatever the hub.
// It reports false after answering the request itself, when they do not read or there is none.
func loadLayouts(w http.ResponseWriter, dev *devFiles, hubs []Hub, hub Hub) (viewconfig.Config, bool) {
	var cfg viewconfig.Config
	var err error
	if dev == nil {
		cfg, err = viewconfig.LoadConfig(hub.ConfigDirs)
	} else {
		cfg, err = dev.layouts()
	}
	if err == nil && len(cfg.Layouts) == 0 {
		err = fmt.Errorf("it holds no layout")
	}
	if err != nil {
		source, change := layoutsSource(dev)
		writeRefusal(w, dev, http.StatusUnprocessableEntity, refusalPage{
			Title: "The layouts cannot be read",
			Lines: []string{fmt.Sprintf("%s: %v", source, err), "Way forward: " + change + "."},
			Hubs:  otherHubLinks(hubs, hub.Shortname),
		})
		return viewconfig.Config{}, false
	}
	return cfg, true
}

// findLayout returns the index of the layout of cfg served under segment, or -1.
func findLayout(cfg viewconfig.Config, segment string) int {
	return slices.IndexFunc(cfg.Layouts, func(layout viewconfig.Layout) bool { return layoutSegment(layout) == segment })
}

// layoutsSource names where the layouts come from and how to change them.
// The source is the key of the hub's config, or in dev mode the dev directory's file.
func layoutsSource(dev *devFiles) (source, change string) {
	if dev == nil {
		return configengine.KeyName(viewconfig.ModuleName, viewconfig.LayoutsKey), "change it with `lym config view` from the prime"
	}
	return dev.layoutsPath(), "change that file, then reload"
}

// refuseLayout answers a request for a layout the hub does not have.
// It names where the hub's first layout is reached and where to add one.
// The layouts are the dev directory's when dev is set.
func refuseLayout(w http.ResponseWriter, hub Hub, dev *devFiles) {
	source, change := layoutsSource(dev)
	http.Error(w, fmt.Sprintf("no such layout; the hub's first layout is at %s; to add one, in %s %s",
		hubURL(hub.Shortname), source, change), http.StatusNotFound)
}

// serveHub redirects to the hub's first layout whose name is not refused.
func (s *Server) serveHub(w http.ResponseWriter, r *http.Request) {
	hub, hubs, ok := s.lookupHub(w, r)
	if !ok {
		return
	}
	cfg, ok := loadLayouts(w, s.dev, hubs, hub)
	if !ok {
		return
	}
	for index, layout := range cfg.Layouts {
		if validateLayoutName(cfg, index) == nil {
			http.Redirect(w, r, layoutURL(hub.Shortname, layout), http.StatusFound)
			return
		}
	}
	writeRefusal(w, s.dev, http.StatusUnprocessableEntity, refusalPage{
		Title: "This layout is refused",
		Lines: []string{validateLayoutName(cfg, 0).Error()},
		Hubs:  otherHubLinks(hubs, hub.Shortname),
	})
}

// serveLayout answers the frame of one layout, or the refusal of a layout that does not validate.
func (s *Server) serveLayout(w http.ResponseWriter, r *http.Request) {
	hub, hubs, ok := s.lookupHub(w, r)
	if !ok {
		return
	}
	cfg, ok := loadLayouts(w, s.dev, hubs, hub)
	if !ok {
		return
	}
	index := findLayout(cfg, r.PathValue("layout"))
	if index < 0 {
		refuseLayout(w, hub, s.dev)
		return
	}
	if err := validateLayout(cfg, index); err != nil {
		writeRefusal(w, s.dev, http.StatusUnprocessableEntity, refusalPage{
			Title: "This layout is refused",
			Lines: []string{err.Error()},
			Hubs:  otherHubLinks(hubs, hub.Shortname),
		})
		return
	}

	layout := cfg.Layouts[index]
	segment := layoutSegment(layout)
	page := framePage{
		Hub:        hub.Shortname,
		Layout:     layout.Name,
		Stylesheet: hubURL(hub.Shortname) + "/s/" + segment + ".css",
		Trigger:    fmt.Sprintf("load, every %ds", int(panelRefresh/time.Second)),
		Hubs:       hubLinks(hubs, hub),
		HeaderURL:  hubURL(hub.Shortname) + "/header",
	}
	for other, tab := range cfg.Layouts {
		if err := validateLayoutName(cfg, other); err != nil {
			page.Refused = append(page.Refused, err.Error())
			continue
		}
		page.Tabs = append(page.Tabs, pageLink{Label: tab.Name, URL: layoutURL(hub.Shortname, tab), Current: other == index})
	}
	pageQuery := r.URL.Query().Encode()
	for tileIndex, tile := range layout.Tiles {
		panelURL := fmt.Sprintf("%s/p/%s?%s=%s&%s=%d&%s=%d", hubURL(hub.Shortname), tile.Panel,
			panelLayoutParam, segment, panelWidthParam, tile.Width, panelHeightParam, tile.Height)
		if pageQuery != "" {
			panelURL += "&" + pageQuery
		}
		page.Tiles = append(page.Tiles, frameTile{Index: tileIndex, URL: panelURL})
	}
	if s.dev != nil {
		page.DevEvery = devEvery
	}
	writePage(w, s.dev, http.StatusOK, "frame.html", page)
}

// hubLinks returns the hub picker's links: every hub with a shortname, two of one shortname each with its path.
func hubLinks(hubs []Hub, current Hub) []pageLink {
	shared := map[string]int{}
	for _, hub := range hubs {
		shared[hub.Shortname]++
	}
	var links []pageLink
	for _, hub := range hubs {
		if hub.Shortname == "" {
			continue
		}
		link := pageLink{Label: hub.Shortname, URL: hubURL(hub.Shortname), Current: hub.Path == current.Path}
		if shared[hub.Shortname] > 1 {
			link.Path = hub.Path
		}
		links = append(links, link)
	}
	return links
}

// otherHubLinks returns one link for each shortname of hubs other than refused.
// Hubs that share a shortname share its one URL, so they get one link.
func otherHubLinks(hubs []Hub, refused string) []pageLink {
	linked := map[string]bool{"": true, refused: true}
	var links []pageLink
	for _, hub := range hubs {
		if linked[hub.Shortname] {
			continue
		}
		linked[hub.Shortname] = true
		links = append(links, pageLink{Label: hub.Shortname, URL: hubURL(hub.Shortname)})
	}
	return links
}

// serveStylesheet answers the stylesheet that places the tiles of one layout.
func (s *Server) serveStylesheet(w http.ResponseWriter, r *http.Request) {
	hub, hubs, ok := s.lookupHub(w, r)
	if !ok {
		return
	}
	cfg, ok := loadLayouts(w, s.dev, hubs, hub)
	if !ok {
		return
	}
	segment, isStylesheet := strings.CutSuffix(r.PathValue("file"), ".css")
	index := findLayout(cfg, segment)
	if !isStylesheet || index < 0 {
		refuseLayout(w, hub, s.dev)
		return
	}
	w.Header().Set("Content-Type", staticContentTypes[".css"])
	// A failed write means the client went away, which the server cannot act on.
	_, _ = w.Write(layoutStylesheet(cfg.Layouts[index]))
}

// panelRequest returns the request a panel of hub renders from, over the query of a panel's route.
// The tile's own parameters become the layout and size, and every other one stays in the request's query.
func (s *Server) panelRequest(hub Hub, hubs []Hub, query url.Values) PanelRequest {
	query = maps.Clone(query)
	// A size that is no number reads as 0, which is below every smallest size.
	width, _ := strconv.Atoi(query.Get(panelWidthParam))
	height, _ := strconv.Atoi(query.Get(panelHeightParam))
	layout := query.Get(panelLayoutParam)
	query.Del(panelLayoutParam)
	query.Del(panelWidthParam)
	query.Del(panelHeightParam)
	return PanelRequest{
		Hub:    hub,
		Hubs:   hubs,
		Layout: layout,
		Size:   Size{Width: width, Height: height},
		Query:  query,
		Now:    s.cfg.Now(),
		Flights: func(key string) (flight, bool) {
			return s.flight(hub.Shortname + "/" + key)
		},
		dev: s.dev,
	}
}

// refuseSmallPanel answers 422 and reports true when size is below the smallest tile panel fits.
func refuseSmallPanel(w http.ResponseWriter, name string, panel Panel, size Size) bool {
	smallest := panel.Smallest()
	if size.Width >= smallest.Width && size.Height >= smallest.Height {
		return false
	}
	http.Error(w, fmt.Sprintf("panel %q needs a width of at least %d and a height of at least %d",
		name, smallest.Width, smallest.Height), http.StatusUnprocessableEntity)
	return true
}

// servePanel renders one panel at the size of its tile.
func (s *Server) servePanel(w http.ResponseWriter, r *http.Request) {
	hub, hubs, ok := s.lookupHub(w, r)
	if !ok {
		return
	}
	name := r.PathValue("panel")
	registry := panels()
	panel, known := registry[name]
	if !known {
		http.Error(w, fmt.Sprintf("there is no panel %q; the panels are: %s",
			name, strings.Join(slices.Sorted(maps.Keys(registry)), ", ")), http.StatusUnprocessableEntity)
		return
	}
	request := s.panelRequest(hub, hubs, r.URL.Query())
	if refuseSmallPanel(w, name, panel, request.Size) {
		return
	}
	var markup bytes.Buffer
	if err := panel.Render(&markup, request); err != nil {
		http.Error(w, fmt.Sprintf("render panel %q: %v", name, err), http.StatusInternalServerError)
		return
	}
	writeHTML(w, http.StatusOK, markup.Bytes())
}
