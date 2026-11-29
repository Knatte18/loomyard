// Package ghrec stands in for GitHub's REST and GraphQL API, the outside thing below a pullrequest client.
//
// A Recording is made while a pullrequest client drives one scenario against a real pull request.
// It holds what GitHub answered, request by request, and what the client read at each step.
// It names the command, date and GitHub API version it was recorded with.
// A Replay is an http.RoundTripper that answers each request from one recording.
// Its Client is the go-github client a test binds a pullrequest client to, so every module above GitHub runs for real.
// The replay's client sets no credentials, since it reaches no server.
// A Recorder sits below githubclient's authenticated transport, so a recording is made through the real auth path,
// and it keeps no request header.
//
// A recording holds the values a test binds as placeholders.
// Such values are a repository's owner and name, and a pull request's number, base branch, head commit, title or body.
// A replay binds each placeholder to the test's own value.
// A bound value shorter than six bytes could occur by chance in an answer, so a recording replaces it in few places.
// It replaces one that is a whole segment, or a run of whole segments, of a request path.
// It also replaces one, other than the number, that is a whole value of a request's query.
// An error text or a kept header that names such a path holds it replaced alike.
// One that names the pull request as #<number> holds the number's placeholder.
// Anywhere else, such as in a request or answer body or a reading's value, a short value stays as it is.
// A request matches a recorded exchange by its method, path, query and JSON body.
// A request that changes something takes the first match from the replay's place on, passing only reads.
// It then moves the place past that match.
// A read takes the first match before the next change.
// With none there, it takes the latest match since the last change passed, as GitHub changed nothing between them.
// Replay answers only what was recorded; a request with no recorded answer fails, naming the request.
//
// Recordings live in this package's testdata directory, one file per scenario.
// The package's tier0 test replays every recording over its scenario.
// Its tier3 test drives each scenario against a real pull request its flags name.
// That test compares each step the client read, whether it failed and its value, with the recording.
// It compares no error text.
// Run with -ghrec.write, the tier3 test writes each recording again instead, and only one that replays.
package ghrec

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/google/go-github/v75/github"
)

// minSubstringBinding is the shortest bound value a recording replaces wherever it occurs.
const minSubstringBinding = 6

// apiPlaceholder is what a recording holds in place of the API root its requests went to,
// so an error text that names a request's URL reads alike over GitHub and over a replay.
const apiPlaceholder = "{api}"

// githubAPIRoot is the root of GitHub's API, which every recorded request went to.
const githubAPIRoot = "https://api.github.com/"

// replayAPIRoot is the root a replay's client sends to.
// The replay answers every request itself, so the name resolves nowhere and no request leaves the process.
const replayAPIRoot = "http://ghrec.invalid/"

// keptHeaders are the response headers a recording keeps:
// the ones go-github reads to decode, page, follow and classify an answer.
var keptHeaders = []string{
	"Content-Type", "Link", "Location", "Retry-After", "X-Github-Otp",
	"X-Ratelimit-Limit", "X-Ratelimit-Remaining", "X-Ratelimit-Used", "X-Ratelimit-Reset", "X-Ratelimit-Resource",
}

//go:embed testdata
var recordings embed.FS

// Source names where a recording came from.
type Source struct {
	// Command is the command that recorded it.
	Command string `json:"command"`
	// Date is the day it was recorded, as YYYY-MM-DD.
	Date string `json:"date"`
	// APIVersion is the GitHub REST API version the client asked for, from its X-GitHub-Api-Version header.
	APIVersion string `json:"api_version"`
}

// Exchange is one request the client sent GitHub and the answer GitHub gave it.
type Exchange struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	// Query is the request's query, encoded with its keys sorted.
	Query string `json:"query,omitempty"`
	// Body is the request's body, JSON as the client sent it.
	Body string `json:"body,omitempty"`
	// Status is the HTTP status GitHub answered with.
	Status int `json:"status,omitempty"`
	// Header holds the answer's headers a recording keeps.
	Header map[string]string `json:"header,omitempty"`
	// Response is the answer's body.
	Response string `json:"response,omitempty"`
	// Err is the text of the failure the request met instead of a whole answer:
	// a transport failure, or a failed read of the answer's body.
	Err string `json:"err,omitempty"`
}

// read reports whether the request changes nothing on GitHub, so a replay may answer it again.
func (e Exchange) read() bool {
	return e.Method == http.MethodGet || e.Method == http.MethodHead
}

// matches reports whether e answers the request want, whose placeholders are already bound alike.
func (e Exchange) matches(want Exchange) bool {
	return e.Method == want.Method && e.Path == want.Path && e.Query == want.Query && sameBody(e.Body, want.Body)
}

// sameBody reports whether two request bodies are the same text or decode to the same JSON value.
func sameBody(recorded, sent string) bool {
	if recorded == sent {
		return true
	}
	var a, b any
	if json.Unmarshal([]byte(recorded), &a) != nil || json.Unmarshal([]byte(sent), &b) != nil {
		return false
	}
	return reflect.DeepEqual(a, b)
}

// describe names a request in a failure.
func (e Exchange) describe() string {
	target := e.Path
	if e.Query != "" {
		target += "?" + e.Query
	}
	if e.Body != "" {
		return fmt.Sprintf("%s %s with body %s", e.Method, target, strings.TrimSpace(e.Body))
	}
	return e.Method + " " + target
}

// Reading is what the client returned at one step of a scenario.
type Reading struct {
	Step string `json:"step"`
	// Value is the step's result as JSON decodes it, nil for a step that returns only an error.
	Value any `json:"value,omitempty"`
	// Err is the text of the error the step failed with.
	Err string `json:"err,omitempty"`
}

// NewReading returns the reading of step, at which the client returned value and err.
// A nil value records no value.
// It panics on a value JSON cannot encode, which no client result is.
func NewReading(step string, value any, err error) Reading {
	reading := Reading{Step: step}
	if err != nil {
		reading.Err = err.Error()
	}
	if value != nil {
		reading.Value = decodeJSON(encodeJSON(value))
	}
	return reading
}

// encodeJSON returns value as JSON text with no HTML escaping, as GitHub and go-github write it.
// It panics on a value JSON cannot encode.
func encodeJSON(value any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		panic(fmt.Sprintf("ghrec: encode %T: %v", value, err))
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

// decodeJSON returns the value JSON text decodes to.
// It panics on text encodeJSON did not write.
func decodeJSON(text string) any {
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		panic(fmt.Sprintf("ghrec: decode %q: %v", text, err))
	}
	return value
}

// Recording is one scenario's exchanges, in the order the client made them, and what the client read at each step.
type Recording struct {
	Source    Source     `json:"source"`
	Exchanges []Exchange `json:"exchanges"`
	Readings  []Reading  `json:"readings"`
}

// Path returns the file of the recording named name in dir.
func Path(dir, name string) string {
	return filepath.Join(dir, name+".json")
}

// Load reads the recording at path.
func Load(path string) (Recording, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Recording{}, fmt.Errorf("ghrec: read recording: %w", err)
	}
	return decodeRecording(path, data)
}

// Save writes rec to path.
func Save(path string, rec Recording) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rec); err != nil {
		return fmt.Errorf("ghrec: encode recording: %w", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("ghrec: write recording: %w", err)
	}
	return nil
}

// Embedded returns the recording named name from the package's testdata directory.
func Embedded(name string) (Recording, error) {
	data, err := recordings.ReadFile("testdata/" + name + ".json")
	if err != nil {
		return Recording{}, fmt.Errorf("ghrec: no recording named %s: %w", name, err)
	}
	return decodeRecording(name, data)
}

// Names returns the name of every recording in the package's testdata directory, sorted.
func Names() []string {
	files, err := fs.Glob(recordings, "testdata/*.json")
	if err != nil {
		panic(fmt.Sprintf("ghrec: list the embedded recordings: %v", err))
	}
	names := make([]string, len(files))
	for i, file := range files {
		names[i] = strings.TrimSuffix(path.Base(file), ".json")
	}
	return names
}

func decodeRecording(name string, data []byte) (Recording, error) {
	var rec Recording
	if err := json.Unmarshal(data, &rec); err != nil {
		return Recording{}, fmt.Errorf("ghrec: decode recording %s: %w", name, err)
	}
	return rec, nil
}

// Bindings maps each placeholder a recording holds, such as "{owner}", to the value it stands for.
type Bindings map[string]string

// withAPI returns a copy of b that also binds the API placeholder to root.
func (b Bindings) withAPI(root string) Bindings {
	bound := Bindings{apiPlaceholder: root}
	for name, value := range b {
		bound[name] = value
	}
	return bound
}

// longestFirst returns the placeholders of b, the one with the longest value first,
// so a value inside another bound value keeps its own placeholder.
func (b Bindings) longestFirst() []string {
	names := make([]string, 0, len(b))
	for name := range b {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if len(b[names[i]]) != len(b[names[j]]) {
			return len(b[names[i]]) > len(b[names[j]])
		}
		return names[i] < names[j]
	})
	return names
}

// placehold replaces in s every bound value of at least minSubstringBinding bytes with its placeholder.
// It looks for each value as escape writes it.
func (b Bindings) placehold(s string, escape func(string) string) string {
	for _, name := range b.longestFirst() {
		if value := b[name]; len(value) >= minSubstringBinding {
			s = strings.ReplaceAll(s, escape(value), name)
		}
	}
	return s
}

// bind replaces every placeholder in s with its bound value, written as escape writes it.
func (b Bindings) bind(s string, escape func(string) string) string {
	for _, name := range b.longestFirst() {
		s = strings.ReplaceAll(s, name, escape(b[name]))
	}
	return s
}

// placeholdPath replaces each run of whole segments of p that equals a bound value with its placeholder.
// In a path under /repos/, the two segments after it are the owner and the repository, whatever other value equals them.
// It then replaces every longer bound value inside a segment.
func (b Bindings) placeholdPath(p string) string {
	segments := strings.Split(p, "/")
	if len(segments) > 3 && segments[1] == "repos" {
		for i, name := range []string{"{owner}", "{repo}"} {
			if segments[2+i] == b[name] {
				segments[2+i] = name
			}
		}
	}
	for start := 0; start < len(segments); start++ {
		for _, name := range b.longestFirst() {
			value := b[name]
			end := start + strings.Count(value, "/") + 1
			if value != "" && end <= len(segments) && strings.Join(segments[start:end], "/") == value {
				segments = slices.Replace(segments, start, end, name)
				break
			}
		}
	}
	return b.placehold(strings.Join(segments, "/"), asText)
}

// placeholdQueryValue returns the placeholder of a value that is wholly a bound value.
// Any other value comes back with every longer bound value inside it replaced.
// The number is left to that second rule, since a short one also reads as a page number.
func (b Bindings) placeholdQueryValue(value string) string {
	for _, name := range b.longestFirst() {
		if name != "{number}" && value != "" && value == b[name] {
			return name
		}
	}
	return b.placehold(value, asText)
}

// placeholdReferences replaces the request paths and the pull request's number where s names them.
// s is an error text or a header value.
// Each path takes its placeholder form, and the number in #<number> takes its placeholder.
// paths come longest first, so a path that opens another is not replaced inside it.
func (b Bindings) placeholdReferences(s string, paths []string) string {
	for _, p := range paths {
		s = replaceWhole(s, p, b.placeholdPath(p))
	}
	if number := b["{number}"]; number != "" {
		s = replaceWhole(s, "#"+number, "#{number}")
	}
	return s
}

// replaceWhole replaces each occurrence of old in s that no letter, digit, underscore or hyphen follows.
func replaceWhole(s, old, replacement string) string {
	whole := regexp.MustCompile(regexp.QuoteMeta(old) + `($|[^\w-])`)
	return whole.ReplaceAllStringFunc(s, func(match string) string { return replacement + match[len(old):] })
}

// mapQuery returns the encoded query raw with each of its values passed through f.
func mapQuery(raw string, f func(string) string) string {
	if raw == "" {
		return ""
	}
	values, _ := url.ParseQuery(raw)
	for _, list := range values {
		for i, value := range list {
			list[i] = f(value)
		}
	}
	return values.Encode()
}

// mapHeader returns a copy of header with each of its values passed through f, nil for a nil header.
func mapHeader(header map[string]string, f func(string) string) map[string]string {
	if header == nil {
		return nil
	}
	mapped := make(map[string]string, len(header))
	for name, value := range header {
		mapped[name] = f(value)
	}
	return mapped
}

// mapReading returns reading with its error text passed through text and its value's JSON through jsonText.
func mapReading(reading Reading, text, jsonText func(string) string) Reading {
	mapped := Reading{Step: reading.Step, Err: text(reading.Err)}
	if reading.Value != nil {
		mapped.Value = decodeJSON(jsonText(encodeJSON(reading.Value)))
	}
	return mapped
}

// asText writes a value as it stands, for a path, a query value or an error text.
func asText(value string) string { return value }

// asJSONString writes a value as it stands inside a JSON string literal.
func asJSONString(value string) string {
	quoted := encodeJSON(value)
	return quoted[1 : len(quoted)-1]
}

// Replay answers a pullrequest client's requests from one recording.
// It is safe for concurrent use.
type Replay struct {
	name     string
	readings []Reading

	mu        sync.Mutex
	exchanges []Exchange
	// next is the index of the first exchange no answer has passed yet.
	next int
	// unanswered records each request the recording held no answer for, in order.
	unanswered []string
}

var _ http.RoundTripper = (*Replay)(nil)

// NewReplay returns a replay of rec, named name in its failures, with its placeholders bound by bindings.
func NewReplay(name string, rec Recording, bindings Bindings) *Replay {
	bound := bindings.withAPI(replayAPIRoot)
	bindText := func(s string) string { return bound.bind(s, asText) }
	bindJSON := func(s string) string { return bound.bind(s, asJSONString) }
	exchanges := make([]Exchange, len(rec.Exchanges))
	for i, exchange := range rec.Exchanges {
		exchange.Path = bindText(exchange.Path)
		exchange.Query = mapQuery(exchange.Query, bindText)
		exchange.Body = bindJSON(exchange.Body)
		exchange.Response = bindJSON(exchange.Response)
		exchange.Err = bindText(exchange.Err)
		exchange.Header = mapHeader(exchange.Header, bindText)
		exchanges[i] = exchange
	}
	readings := make([]Reading, len(rec.Readings))
	for i, reading := range rec.Readings {
		readings[i] = mapReading(reading, bindText, bindJSON)
	}
	return &Replay{name: name, readings: readings, exchanges: exchanges}
}

// Client returns a go-github client whose every request the replay answers.
func (r *Replay) Client() *github.Client {
	client := github.NewClient(&http.Client{Transport: r})
	root, err := url.Parse(replayAPIRoot)
	if err != nil {
		panic(fmt.Sprintf("ghrec: parse the replay's API root: %v", err))
	}
	client.BaseURL = root
	return client
}

// Readings returns what the recorded client read at each step, with its placeholders bound.
func (r *Replay) Readings() []Reading {
	return append([]Reading(nil), r.readings...)
}

// Unanswered returns each request the recording held no answer for, in order.
func (r *Replay) Unanswered() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.unanswered...)
}

// Remaining returns each recorded change at or after the replay's place, in order: the changes no request has asked for.
func (r *Replay) Remaining() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var remaining []string
	for _, exchange := range r.exchanges[r.next:] {
		if !exchange.read() {
			remaining = append(remaining, exchange.describe())
		}
	}
	return remaining
}

// RoundTrip implements http.RoundTripper by answering req from the recording.
func (r *Replay) RoundTrip(req *http.Request) (*http.Response, error) {
	body, err := readBody(req)
	if err != nil {
		return nil, err
	}
	answer, err := r.answer(Exchange{Method: req.Method, Path: req.URL.Path, Query: req.URL.Query().Encode(), Body: body})
	if err != nil {
		return nil, err
	}
	if answer.Err != "" {
		// The text stays bare, so an http.Client wraps it as it wrapped the recorded failure.
		return nil, errors.New(answer.Err)
	}
	header := http.Header{}
	for name, value := range answer.Header {
		header.Set(name, value)
	}
	return &http.Response{
		Status:        fmt.Sprintf("%d %s", answer.Status, http.StatusText(answer.Status)),
		StatusCode:    answer.Status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        header,
		Body:          io.NopCloser(strings.NewReader(answer.Response)),
		ContentLength: int64(len(answer.Response)),
		Request:       req,
	}, nil
}

// answer returns the recorded answer to want.
// A request that changes something takes the first recorded match from the replay's place on, passing only reads.
// It then moves the place past that match.
// A read takes the first match before the next change.
// With none there, it takes the latest match since the last change the replay passed.
func (r *Replay) answer(want Exchange) (Exchange, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := r.next; i < len(r.exchanges); i++ {
		exchange := r.exchanges[i]
		if exchange.matches(want) {
			r.next = i + 1
			return exchange, nil
		}
		if !exchange.read() {
			break
		}
	}
	if want.read() {
		for i := r.next - 1; i >= 0 && r.exchanges[i].read(); i-- {
			if r.exchanges[i].matches(want) {
				return r.exchanges[i], nil
			}
		}
	}
	described := want.describe()
	r.unanswered = append(r.unanswered, described)
	return Exchange{}, fmt.Errorf("ghrec: recording %s holds no answer to %s after exchange %d", r.name, described, r.next)
}

// readBody returns req's body as text and leaves req able to send it again.
func readBody(req *http.Request) (string, error) {
	if req.Body == nil {
		return "", nil
	}
	data, err := io.ReadAll(req.Body)
	if err != nil {
		return "", fmt.Errorf("ghrec: read the request body: %w", err)
	}
	if err := req.Body.Close(); err != nil {
		return "", fmt.Errorf("ghrec: close the request body: %w", err)
	}
	req.Body = io.NopCloser(bytes.NewReader(data))
	return string(data), nil
}
