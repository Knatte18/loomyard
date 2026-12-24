// record.go holds the Recorder, which passes a client's requests to real GitHub and keeps their answers for a Recording.

package ghrec

import (
	"bytes"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"
)

// apiVersionHeader is the request header that names the GitHub REST API version the client asks for.
const apiVersionHeader = "X-GitHub-Api-Version"

// Recorder is an http.RoundTripper that passes each request to a real transport and keeps the answer.
// A 401 answer that the same request follows at once is dropped as an authentication retry.
// It is safe for concurrent use.
type Recorder struct {
	transport http.RoundTripper

	mu         sync.Mutex
	exchanges  []Exchange
	apiVersion string
}

var _ http.RoundTripper = (*Recorder)(nil)

// NewRecorder returns a recorder that sends every request through transport.
func NewRecorder(transport http.RoundTripper) *Recorder {
	return &Recorder{transport: transport}
}

// RoundTrip implements http.RoundTripper by sending req through the real transport and keeping what came back.
func (r *Recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	body, err := readBody(req)
	if err != nil {
		return nil, err
	}
	exchange := Exchange{Method: req.Method, Path: req.URL.Path, Query: req.URL.Query().Encode(), Body: body}
	resp, err := r.transport.RoundTrip(req)
	if err != nil {
		exchange.Err = err.Error()
		r.keep(exchange, req.Header.Get(apiVersionHeader))
		return nil, err
	}
	data, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		// Returned bare, so the client reads the same text a replay of this exchange gives it.
		exchange.Err = err.Error()
		r.keep(exchange, req.Header.Get(apiVersionHeader))
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(data))
	exchange.Status = resp.StatusCode
	exchange.Response = string(data)
	for _, name := range keptHeaders {
		if value := resp.Header.Get(name); value != "" {
			if exchange.Header == nil {
				exchange.Header = map[string]string{}
			}
			exchange.Header[name] = value
		}
	}
	r.keep(exchange, req.Header.Get(apiVersionHeader))
	return resp, nil
}

// keep adds exchange to the kept exchanges, in place of a last one that is a 401 answer to the same request.
// An apiVersion that is not empty becomes the recording's API version.
func (r *Recorder) keep(exchange Exchange, apiVersion string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n := len(r.exchanges); n > 0 && r.exchanges[n-1].Status == http.StatusUnauthorized && r.exchanges[n-1].matches(exchange) {
		r.exchanges = r.exchanges[:n-1]
	}
	r.exchanges = append(r.exchanges, exchange)
	if apiVersion != "" {
		r.apiVersion = apiVersion
	}
}

// requestPaths returns the path of every kept exchange, longest first.
// The caller holds r.mu.
func (r *Recorder) requestPaths() []string {
	paths := make([]string, len(r.exchanges))
	for i, exchange := range r.exchanges {
		paths[i] = exchange.Path
	}
	slices.SortFunc(paths, func(a, b string) int { return len(b) - len(a) })
	return paths
}

// Recording returns what the recorder kept, with the bound values replaced by their placeholders.
// command names what recorded it, recordedOn the day it ran, and readings what the client read at the scenario's steps.
func (r *Recorder) Recording(command string, recordedOn time.Time, bindings Bindings, readings []Reading) Recording {
	bound := bindings.withAPI(githubAPIRoot)
	placeholdText := func(s string) string { return bound.placehold(s, asText) }
	placeholdJSON := func(s string) string { return bound.placehold(s, asJSONString) }

	r.mu.Lock()
	defer r.mu.Unlock()
	paths := r.requestPaths()
	// The references go first: they find each path as the client sent it, before any value inside it is replaced.
	placeholdReference := func(s string) string { return placeholdText(bound.placeholdReferences(s, paths)) }
	rec := Recording{
		Source:    Source{Command: command, Date: recordedOn.Format(time.DateOnly), APIVersion: r.apiVersion},
		Exchanges: make([]Exchange, len(r.exchanges)),
		Readings:  make([]Reading, len(readings)),
	}
	for i, exchange := range r.exchanges {
		exchange.Path = bound.placeholdPath(exchange.Path)
		exchange.Query = mapQuery(exchange.Query, bound.placeholdQueryValue)
		exchange.Body = placeholdJSON(exchange.Body)
		exchange.Response = placeholdJSON(exchange.Response)
		exchange.Err = placeholdReference(exchange.Err)
		exchange.Header = mapHeader(exchange.Header, placeholdReference)
		rec.Exchanges[i] = exchange
	}
	for i, reading := range readings {
		rec.Readings[i] = mapReading(reading, placeholdReference, placeholdJSON)
	}
	return rec
}
