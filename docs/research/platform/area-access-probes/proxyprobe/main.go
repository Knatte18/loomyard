//go:build ignore

// proxyprobe tries the socket filter and a logging HTTP CONNECT proxy together with Landlock's TCP port rule.
// It runs a minimal CONNECT proxy on a loopback port in its own process, outside every ruleset.
// The proxy logs the host, port and upstream dial time of each connection.
// Section 1 runs network commands with no proxy, through confine with no restriction and with -no-udp.
// It shows what the socket filter breaks.
// Section 2 runs curl, git over HTTPS and go mod download with the proxy in their environment.
// It runs them under -no-udp alone and under -no-udp with -tcp-port allowing only the proxy's port.
// It lists the hosts the proxy saw.
// Section 3 times each of the three programs -count times direct and -count times through the proxy.
// The proxied runs take both restrictions; the two kinds alternate, and it prints every sample and the medians.
// Section 4 times -count loopback connections to an echo server, direct and through the proxy.
// Run it through run.sh beside this directory, in an empty working directory.
// go mod download keeps its module cache there.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// commandTimeout bounds each command, so a resolver that waits out its retries does not stall the probe.
const commandTimeout = 60 * time.Second

// upstreamDialTimeout bounds the proxy's connect to the host a client names.
const upstreamDialTimeout = 10 * time.Second

// outputLines is how many lines of a command's output the probe prints.
const outputLines = 3

// The remote targets every program reaches.
const (
	curlURL   = "https://github.com/"
	gitURL    = "https://github.com/golang/example"
	goModule  = "rsc.io/quote@v1.5.2"
	digTarget = "github.com"
)

// connection is one CONNECT the proxy served.
type connection struct {
	tag  string
	host string
	dial time.Duration
	err  error
}

// proxy is a minimal HTTP CONNECT proxy that logs each connection under the tag current when it arrived.
type proxy struct {
	mu          sync.Mutex
	tag         string
	connections []connection
}

func (p *proxy) setTag(tag string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tag = tag
}

// served answers the connections logged under tag.
func (p *proxy) served(tag string) []connection {
	p.mu.Lock()
	defer p.mu.Unlock()
	var matching []connection
	for _, c := range p.connections {
		if c.tag == tag {
			matching = append(matching, c)
		}
	}
	return matching
}

func (p *proxy) serve(listener net.Listener) {
	for {
		client, err := listener.Accept()
		if err != nil {
			return
		}
		go p.handle(client)
	}
}

func (p *proxy) handle(client net.Conn) {
	defer client.Close()
	reader := bufio.NewReader(client)
	request, err := http.ReadRequest(reader)
	if err != nil {
		return
	}
	p.mu.Lock()
	tag := p.tag
	p.mu.Unlock()
	if request.Method != http.MethodConnect {
		p.record(connection{tag: tag, host: request.Host, err: fmt.Errorf("refused %s, not CONNECT", request.Method)})
		io.WriteString(client, "HTTP/1.1 405 Method Not Allowed\r\nContent-Length: 0\r\n\r\n")
		return
	}
	start := time.Now()
	upstream, err := net.DialTimeout("tcp", request.Host, upstreamDialTimeout)
	p.record(connection{tag: tag, host: request.Host, dial: time.Since(start), err: err})
	if err != nil {
		io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
		return
	}
	defer upstream.Close()
	io.WriteString(client, "HTTP/1.1 200 Connection established\r\n\r\n")
	done := make(chan struct{})
	go func() {
		io.Copy(upstream, reader)
		upstream.(*net.TCPConn).CloseWrite()
		close(done)
	}()
	io.Copy(client, upstream)
	<-done
}

func (p *proxy) record(c connection) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.connections = append(p.connections, c)
}

// prober runs commands through confine and keeps the proxy whose log it reads.
type prober struct {
	confine  string
	netprobe string
	proxy    *proxy
	proxyURL string
	port     int
	workDir  string
	// runs counts the commands run so far, and lastTag is the proxy tag of the latest one.
	runs    int
	lastTag string
}

// program is one command the probe runs; resetsCache has the run clear the module cache first.
type program struct {
	name        string
	argv        []string
	resetsCache bool
}

// restriction is one set of confine flags and whether the command gets the proxy in its environment.
type restriction struct {
	name    string
	flags   []string
	proxied bool
	// proxyHost names the proxy in the environment in place of 127.0.0.1 when set.
	proxyHost string
}

// outcome is what one command run gave.
type outcome struct {
	elapsed time.Duration
	exit    string
	output  string
}

func main() {
	confine := flag.String("confine", "", "the confine binary")
	netprobe := flag.String("netprobe", "", "the netprobe binary, for its -resolve mode")
	count := flag.Int("count", 20, "the timed runs of each program, direct and through the proxy each")
	flag.Parse()
	workDir, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	p := &proxy{}
	go p.serve(listener)
	port := listener.Addr().(*net.TCPAddr).Port
	pr := &prober{
		confine:  *confine,
		netprobe: *netprobe,
		proxy:    p,
		proxyURL: fmt.Sprintf("http://127.0.0.1:%d", port),
		port:     port,
		workDir:  workDir,
	}
	fmt.Printf("proxy listens on 127.0.0.1:%d\n", port)
	pr.filterBreakage()
	pr.throughProxy()
	pr.timing(*count)
	pr.loopbackTiming(*count)
}

// loopbackTiming times one connect and one 1-byte round trip to a loopback echo server, direct and through the proxy,
// so the proxy's own cost per connection shows without the network's spread.
func (pr *prober) loopbackTiming(count int) {
	fmt.Printf("== section 4: %d loopback connections with one round trip each, direct and through the proxy\n", count)
	echo, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				io.Copy(c, c)
			}()
		}
	}()
	target := echo.Addr().String()
	pr.proxy.setTag("loopback")
	var direct, proxied []time.Duration
	for range count {
		direct = append(direct, roundTrip(target, ""))
		proxied = append(proxied, roundTrip(fmt.Sprintf("127.0.0.1:%d", pr.port), target))
	}
	fmt.Printf("loopback direct µs:  %s\n", formatMicroseconds(direct))
	fmt.Printf("loopback proxied µs: %s\n", formatMicroseconds(proxied))
	fmt.Printf("loopback median: direct %dµs, proxied %dµs, added %dµs per connection\n",
		median(direct).Microseconds(), median(proxied).Microseconds(), (median(proxied) - median(direct)).Microseconds())
}

// roundTrip connects to address, sends CONNECT for target when target is set, then sends one byte and reads it back.
// It answers the time from the dial to the echoed byte.
func roundTrip(address, target string) time.Duration {
	start := time.Now()
	c, err := net.Dial("tcp", address)
	if err != nil {
		panic(err)
	}
	defer c.Close()
	reader := bufio.NewReader(c)
	if target != "" {
		fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
		response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
		if err != nil || response.StatusCode != http.StatusOK {
			panic(fmt.Sprintf("CONNECT %s: %v", target, err))
		}
	}
	if _, err := c.Write([]byte{1}); err != nil {
		panic(err)
	}
	if _, err := reader.ReadByte(); err != nil {
		panic(err)
	}
	return time.Since(start)
}

func formatMicroseconds(samples []time.Duration) string {
	var parts []string
	for _, s := range samples {
		parts = append(parts, fmt.Sprint(s.Microseconds()))
	}
	return strings.Join(parts, " ")
}

func (pr *prober) curl() program {
	return program{name: "curl", argv: []string{"curl", "-sS", "-o", "/dev/null", "-m", "30", "-w", "%{http_code}\n", curlURL}}
}

func (pr *prober) git() program {
	return program{name: "git", argv: []string{"git", "ls-remote", gitURL, "HEAD"}}
}

func (pr *prober) goDownload() program {
	return program{name: "go", argv: []string{"go", "mod", "download", goModule}, resetsCache: true}
}

func (pr *prober) portRule() []string {
	return []string{"-no-udp", "-tcp-port", fmt.Sprint(pr.port)}
}

func (pr *prober) filterBreakage() {
	fmt.Println("== section 1: no proxy, with no restriction and with -no-udp")
	programs := []program{
		{name: "getent hosts", argv: []string{"getent", "hosts", digTarget}},
		{name: "getent ahosts localhost", argv: []string{"getent", "ahosts", "localhost"}},
		{name: "dig udp", argv: []string{"dig", "+time=2", "+tries=1", "+short", digTarget}},
		{name: "dig tcp", argv: []string{"dig", "+tcp", "+time=2", "+tries=1", "+short", digTarget}},
		{name: "ping", argv: []string{"ping", "-c", "1", "-W", "2", "127.0.0.1"}},
		{name: "go resolver", argv: []string{pr.netprobe, "-resolve", digTarget}},
		pr.curl(),
		pr.git(),
		pr.goDownload(),
	}
	restrictions := []restriction{{name: "no restriction"}, {name: "-no-udp", flags: []string{"-no-udp"}}}
	for _, prog := range programs {
		for _, r := range restrictions {
			result := pr.run(prog, r)
			fmt.Printf("%-24s %-16s %-10s %6.0fms  %s\n", prog.name, r.name, result.exit, milliseconds(result.elapsed), result.output)
		}
	}
}

func (pr *prober) throughProxy() {
	fmt.Println("== section 2: through the proxy")
	restrictions := []restriction{
		{name: "-no-udp", flags: []string{"-no-udp"}, proxied: true},
		{name: "-no-udp, port rule", flags: pr.portRule(), proxied: true},
	}
	programs := []program{pr.curl(), pr.git(), pr.goDownload()}
	for _, r := range restrictions {
		for _, prog := range programs {
			pr.runAndListHosts(prog, r)
		}
	}
	named := pr.curl()
	named.name = "curl, proxy named localhost"
	pr.runAndListHosts(named, restriction{name: "-no-udp, port rule", flags: pr.portRule(), proxied: true, proxyHost: "localhost"})
	for _, prog := range []program{pr.curl(), {name: "dig tcp", argv: []string{"dig", "+tcp", "+time=2", "+tries=1", "+short", digTarget}}} {
		prog.name += ", no proxy"
		pr.runAndListHosts(prog, restriction{name: "-no-udp, port rule", flags: pr.portRule()})
	}
}

func (pr *prober) runAndListHosts(prog program, r restriction) {
	result := pr.run(prog, r)
	fmt.Printf("%-30s %-20s %-10s %6.0fms  %s\n", prog.name, r.name, result.exit, milliseconds(result.elapsed), result.output)
	for _, c := range pr.proxy.served(pr.lastTag) {
		fmt.Printf("    proxy saw %-40s dial %5.1fms %s\n", c.host, milliseconds(c.dial), errorText(c.err))
	}
}

func (pr *prober) timing(count int) {
	fmt.Printf("== section 3: %d timed runs of each program, direct and through the proxy under -no-udp and the port rule\n", count)
	direct := restriction{name: "direct"}
	proxied := restriction{name: "proxied", flags: pr.portRule(), proxied: true}
	for _, prog := range []program{pr.curl(), pr.git(), pr.goDownload()} {
		var directTimes, proxiedTimes, dials []time.Duration
		var connectionCounts []int
		for range count {
			d := pr.run(prog, direct)
			directTimes = append(directTimes, d.elapsed)
			x := pr.run(prog, proxied)
			proxiedTimes = append(proxiedTimes, x.elapsed)
			served := pr.proxy.served(pr.lastTag)
			connectionCounts = append(connectionCounts, len(served))
			for _, c := range served {
				dials = append(dials, c.dial)
			}
			if d.exit != "exit 0" || x.exit != "exit 0" {
				fmt.Printf("%s: direct %s, proxied %s: %s\n", prog.name, d.exit, x.exit, x.output)
			}
		}
		connections := medianInt(connectionCounts)
		added := median(proxiedTimes) - median(directTimes)
		fmt.Printf("%s direct ms:  %s\n", prog.name, formatSamples(directTimes))
		fmt.Printf("%s proxied ms: %s\n", prog.name, formatSamples(proxiedTimes))
		fmt.Printf("%s connections per proxied run: %v\n", prog.name, connectionCounts)
		fmt.Printf("%s median: direct %.1fms, proxied %.1fms, added %.1fms over %d connections, %.1fms per connection; median upstream dial %.1fms\n",
			prog.name, milliseconds(median(directTimes)), milliseconds(median(proxiedTimes)), milliseconds(added), connections,
			milliseconds(added)/float64(max(connections, 1)), milliseconds(median(dials)))
	}
}

func (pr *prober) run(prog program, r restriction) outcome {
	pr.runs++
	pr.lastTag = fmt.Sprintf("run-%d", pr.runs)
	pr.proxy.setTag(pr.lastTag)
	if prog.resetsCache {
		os.RemoveAll(filepath.Join(pr.workDir, "modcache"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	args := append(append(append([]string{}, r.flags...), "--"), prog.argv...)
	command := exec.CommandContext(ctx, pr.confine, args...)
	command.Env = pr.environment(r)
	start := time.Now()
	output, err := command.CombinedOutput()
	elapsed := time.Since(start)
	exit := "exit 0"
	if err != nil {
		exit = err.Error()
		if exitErr, ok := err.(*exec.ExitError); ok {
			exit = fmt.Sprintf("exit %d", exitErr.ExitCode())
		}
	}
	return outcome{elapsed: elapsed, exit: exit, output: firstLines(string(output))}
}

// environment answers this process's environment with every proxy variable removed.
// It adds a module cache under the working directory, and the proxy's URL when r is proxied.
func (pr *prober) environment(r restriction) []string {
	var env []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasSuffix(strings.ToLower(name), "_proxy") {
			continue
		}
		env = append(env, entry)
	}
	env = append(env,
		"GOMODCACHE="+filepath.Join(pr.workDir, "modcache"),
		"GOFLAGS=-modcacherw",
		"GOTOOLCHAIN=local",
		"GIT_TERMINAL_PROMPT=0",
	)
	if r.proxied {
		proxyURL := pr.proxyURL
		if r.proxyHost != "" {
			proxyURL = fmt.Sprintf("http://%s:%d", r.proxyHost, pr.port)
		}
		for _, name := range []string{"https_proxy", "HTTPS_PROXY", "http_proxy", "HTTP_PROXY"} {
			env = append(env, name+"="+proxyURL)
		}
	}
	return env
}

func firstLines(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) > outputLines {
		lines = append(lines[:outputLines], fmt.Sprintf("(%d more lines)", len(lines)-outputLines))
	}
	return strings.Join(lines, " | ")
}

func median(samples []time.Duration) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	sorted := slices.Clone(samples)
	slices.Sort(sorted)
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	return (sorted[middle-1] + sorted[middle]) / 2
}

func medianInt(samples []int) int {
	sorted := slices.Clone(samples)
	slices.Sort(sorted)
	return sorted[len(sorted)/2]
}

func formatSamples(samples []time.Duration) string {
	var parts []string
	for _, s := range samples {
		parts = append(parts, fmt.Sprintf("%.0f", milliseconds(s)))
	}
	return strings.Join(parts, " ")
}

func milliseconds(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
