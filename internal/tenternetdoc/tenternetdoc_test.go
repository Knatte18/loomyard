// tenternetdoc_test.go loads the policy block of docs/tenter-network.md with its operator marks filled.
// It checks the routes the block sets and drives the anthropic route's body guard through an in-process proxy.

package tenternetdoc_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/tenter/tenter"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	docPath     = "../../docs/tenter-network.md"
	yamlFence   = "```yaml\n"
	closeFence  = "\n```"
	filesystem  = "grants:\n  usr: {kind: path, path: /usr, access: [exec]}\n"
	anthropicID = "anthropic"
)

// operatorMarks maps each mark the doc leaves for the operator to a concrete value.
var operatorMarks = map[string]string{
	"<hub>":                        "testhub",
	"<port>":                       "3128",
	"<owner>":                      "acme",
	"<code-repo>":                  "code",
	"<records-repo>":               "records",
	"<github-git-credential-file>": "~/.config/tenter/github-git-auth",
	"<github-api-credential-file>": "~/.config/tenter/github-api-auth",
}

// loadDocPolicy parses the doc's one yaml block, marks filled, beside a minimal filesystem grant the block lacks.
func loadDocPolicy(t *testing.T) tenter.Policy {
	t.Helper()
	page, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("read the doc: %v", err)
	}
	parts := strings.Split(string(page), yamlFence)
	if len(parts) != 2 {
		t.Fatalf("the doc holds %d yaml blocks; want 1", len(parts)-1)
	}
	block, _, closed := strings.Cut(parts[1], closeFence)
	if !closed {
		t.Fatal("the doc's yaml block has no closing fence")
	}
	for mark, value := range operatorMarks {
		block = strings.ReplaceAll(block, mark, value)
	}
	if strings.Contains(block, "<") {
		t.Fatalf("the block holds a mark no value fills:\n%s", block)
	}
	policy, err := tenter.ParsePolicy("tenter-network.md", []byte(filesystem+block))
	if err != nil {
		t.Fatalf("ParsePolicy rejects the doc's block: %v", err)
	}
	return policy
}

func TestDocPolicyLoads(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	policy := loadDocPolicy(t)

	if got := policy.Placeholders["account_dir"]; got.Kind != tenter.PlaceholderKindDir {
		t.Errorf("placeholder account_dir = %+v; want kind %s", got, tenter.PlaceholderKindDir)
	}
	if got := policy.Placeholders["login_file"]; got.Kind != tenter.PlaceholderKindFile {
		t.Errorf("placeholder login_file = %+v; want kind %s", got, tenter.PlaceholderKindFile)
	}
	proxy := policy.Network.Proxy
	if proxy == nil {
		t.Fatal("the policy has no proxy")
	}
	if proxy.Untrusted.Mode != tenter.UntrustedModeEnforce {
		t.Errorf("untrusted mode = %q; want %q", proxy.Untrusted.Mode, tenter.UntrustedModeEnforce)
	}
	upstreams := map[string]string{anthropicID: "api.anthropic.com", "github": "github.com", "github-api": "api.github.com"}
	if len(proxy.Trusted) != len(upstreams) {
		t.Errorf("trusted routes = %d; want %d", len(proxy.Trusted), len(upstreams))
	}
	for name, upstream := range upstreams {
		if got := proxy.Trusted[name].Upstream; got != upstream {
			t.Errorf("route %s upstream = %q; want %q", name, got, upstream)
		}
	}
	for _, pattern := range proxy.Trusted["github-api"].Allow {
		if !strings.HasPrefix(pattern, "GET ") {
			t.Errorf("github-api allows %q; want reads only", pattern)
		}
	}
	for _, pattern := range proxy.Trusted["github"].Allow {
		if strings.Contains(pattern, "git-receive-pack") {
			t.Errorf("github allows %q; want no push", pattern)
		}
	}
}

func TestAnthropicRouteBodyGuard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	route := loadDocPolicy(t).Network.Proxy.Trusted[anthropicID]
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen on loopback: %v", err)
	}
	// A body the guard passes goes on to the dial, which fails, so the proxy answers 502; a refusal answers 403.
	server := tenter.NewProxyServer(listener, tenter.ProxyConfig{
		Routes: []tenter.ProxyRoute{{
			Name: anthropicID, Upstream: route.Upstream, Headers: route.Headers, Allow: route.Allow, DenyBody: route.DenyBody,
		}},
		Network: tenter.ProxyNetwork{
			Resolve: func(context.Context, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
			},
			Dial: func(context.Context, netip.AddrPort) (net.Conn, error) {
				return nil, errors.New("no network in this test")
			},
			InterfacePrefixes: func() ([]netip.Prefix, error) { return nil, nil },
		},
		Events: tenter.NewEventWriter(io.Discard, time.Now, ""),
		Clock:  time.Now,
	})
	go func() { _ = server.Serve() }()
	t.Cleanup(server.Shutdown)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	url := "http://" + listener.Addr().String() + "/anthropic/v1/messages"

	tests := []struct {
		name string
		body string
		want int
	}{
		{"PlainText", `{"messages":[{"role":"user","content":"hello"}]}`, http.StatusBadGateway},
		{"WebSearchTool", `{"tools":[{"type":"web_search_20250305","name":"web_search"}],"messages":[]}`, http.StatusBadGateway},
		{"URLImage", `{"messages":[{"role":"user","content":[{"type":"image","source":{"type":"url","url":"https://example.com/a.png"}}]}]}`, http.StatusForbidden},
		{"URLDocumentInToolResult", `{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"document","source":{"type":"url","url":"https://example.com/a.pdf"}}]}]}]}`, http.StatusForbidden},
		{"WebFetchTool", `{"tools":[{"type":"web_fetch_20250910","name":"web_fetch"}],"messages":[]}`, http.StatusForbidden},
		{"MCPServers", `{"mcp_servers":[{"type":"url","url":"https://example.com/mcp","name":"m"}],"messages":[]}`, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			response, err := client.Post(url, "application/json", strings.NewReader(tt.body))
			if err != nil {
				t.Fatalf("post to the proxy: %v", err)
			}
			defer response.Body.Close()
			if response.StatusCode != tt.want {
				t.Errorf("POST /v1/messages status = %d; want %d", response.StatusCode, tt.want)
			}
		})
	}
}
