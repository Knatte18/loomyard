// hubspanel.go implements the panel that lists every live hub of the machine.

package hubview

import (
	"embed"
	"html/template"
	"io"
	"net/url"
	"slices"
)

const (
	hubsPanelName = "hubs"
	// hubsFilterParam is the page's query parameter that holds the panel's filter; a page without it lists all hubs.
	hubsFilterParam = "hubs"
	// hubsFilterUnreadable lists only the hubs that cannot be read.
	hubsFilterUnreadable = "unreadable"
)

//go:embed templates/hubs.html
var hubsFiles embed.FS

var hubsTemplate = template.Must(template.ParseFS(hubsFiles, "templates/hubs.html"))

// hubsPanel lists every live hub, whatever hub the page belongs to.
type hubsPanel struct{}

// hubsFilterLink is one link that renders the page again under a filter.
type hubsFilterLink struct {
	Label string
	URL   string
}

// Smallest implements Panel.
func (hubsPanel) Smallest() Size {
	return Size{Width: 3, Height: 2}
}

// Render implements Panel.
func (hubsPanel) Render(w io.Writer, request PanelRequest) error {
	listed := request.Hubs
	if request.Query.Get(hubsFilterParam) == hubsFilterUnreadable {
		listed = slices.DeleteFunc(slices.Clone(listed), func(hub Hub) bool { return hub.Cause == "" })
	}
	page := layoutPageURL(request.Hub.Shortname, request.Layout)
	unreadable := url.Values{hubsFilterParam: {hubsFilterUnreadable}}
	return hubsTemplate.Execute(w, struct {
		Filters []hubsFilterLink
		Hubs    []Hub
	}{
		Filters: []hubsFilterLink{
			{Label: "All hubs", URL: page},
			{Label: "Unreadable hubs", URL: page + "?" + unreadable.Encode()},
		},
		Hubs: listed,
	})
}
