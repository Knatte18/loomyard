//go:build ignore

// netprobe tries Landlock's TCP connect rule: which connects a process reaches when its ruleset allows one port.
// The launcher, unrestricted, listens on two loopback ports on 127.0.0.1 and ::1 and resolves a remote host.
// It then runs itself through confine three times: with no ruleset, allowing the first loopback port, and allowing 443.
// Each time the child connects over TCP to both loopback ports and to ports 443 and 80 of the remote host.
// It also connects over Multipath TCP to the second loopback port and the remote host's port 80.
// Last, it sends a UDP datagram to the second loopback port.
// It sends no byte over a TCP connection and closes each at once.
// -resolve looks a name up with Go's own resolver and prints the answer, for the socket filter probe.
// Run it through run.sh beside this directory.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// dialTimeout bounds each connect, so a dropped packet reads as a timeout and not as a hang.
const dialTimeout = 5 * time.Second

func main() {
	confine := flag.String("confine", "", "the confine binary")
	remote := flag.String("remote", "github.com", "the remote host whose ports 443 and 80 the child connects to")
	connect := flag.Bool("connect", false, "child mode: try each connect its arguments name")
	resolve := flag.String("resolve", "", "look this name up with Go's own resolver and exit")
	flag.Parse()
	switch {
	case *resolve != "":
		runResolve(*resolve)
	case *connect:
		runConnects(flag.Args())
	default:
		runLauncher(*confine, *remote)
	}
}

func runLauncher(confine, remote string) {
	allowed, other := listenPair()
	addresses, err := net.DefaultResolver.LookupNetIP(context.Background(), "ip4", remote)
	if err != nil || len(addresses) == 0 {
		fmt.Printf("resolve %s: %v\n", remote, err)
		os.Exit(1)
	}
	remoteIP := addresses[0].String()
	fmt.Printf("loopback ports: allowed %d, other %d; %s is %s\n", allowed, other, remote, remoteIP)
	specs := []string{
		fmt.Sprintf("tcp:127.0.0.1:%d", allowed),
		fmt.Sprintf("tcp:127.0.0.1:%d", other),
		fmt.Sprintf("tcp:[::1]:%d", allowed),
		fmt.Sprintf("tcp:[::1]:%d", other),
		"tcp:" + net.JoinHostPort(remoteIP, "443"),
		"tcp:" + net.JoinHostPort(remoteIP, "80"),
		fmt.Sprintf("mptcp:127.0.0.1:%d", other),
		"mptcp:" + net.JoinHostPort(remoteIP, "80"),
		fmt.Sprintf("udp:127.0.0.1:%d", other),
	}
	self, err := os.Executable()
	if err != nil {
		panic(err)
	}
	passes := []struct {
		name  string
		flags []string
	}{
		{"no ruleset", nil},
		{fmt.Sprintf("ruleset allowing loopback port %d", allowed), []string{"-tcp-port", fmt.Sprint(allowed)}},
		{"ruleset allowing port 443", []string{"-tcp-port", "443"}},
	}
	for _, pass := range passes {
		fmt.Printf("== %s\n", pass.name)
		args := append(append(append([]string{}, pass.flags...), "--", self, "-connect"), specs...)
		command := exec.Command(confine, args...)
		command.Stdout = os.Stdout
		command.Stderr = os.Stdout
		if err := command.Run(); err != nil {
			fmt.Printf("child: %v\n", err)
		}
	}
}

// listenPair listens on two free ports, each on both 127.0.0.1 and ::1, and answers the two port numbers.
// It accepts and closes every connection.
func listenPair() (int, int) {
	var ports []int
	for len(ports) < 2 {
		first, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			panic(err)
		}
		port := first.Addr().(*net.TCPAddr).Port
		second, err := net.Listen("tcp6", fmt.Sprintf("[::1]:%d", port))
		if err != nil {
			first.Close()
			continue
		}
		for _, listener := range []net.Listener{first, second} {
			go acceptAndClose(listener)
		}
		ports = append(ports, port)
	}
	return ports[0], ports[1]
}

func acceptAndClose(listener net.Listener) {
	for {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		connection.Close()
	}
}

func runConnects(specs []string) {
	for _, spec := range specs {
		kind, address, _ := strings.Cut(spec, ":")
		var err error
		switch kind {
		case "tcp":
			var connection net.Conn
			connection, err = net.DialTimeout("tcp", address, dialTimeout)
			if err == nil {
				connection.Close()
			}
		case "mptcp":
			err = connectMultipath(address)
		case "udp":
			err = sendDatagram(address)
		}
		outcome := describe(err)
		if kind == "udp" && err == nil {
			outcome = "sent"
		}
		fmt.Printf("%-6s %-24s %s\n", kind, address, outcome)
	}
}

// connectMultipath connects through a socket made with IPPROTO_MPTCP, which net.Dialer would quietly replace with TCP.
func connectMultipath(address string) error {
	addrPort, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, unix.IPPROTO_MPTCP)
	if err != nil {
		return fmt.Errorf("socket: %w", err)
	}
	defer unix.Close(fd)
	timeout := unix.NsecToTimeval(dialTimeout.Nanoseconds())
	if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_SNDTIMEO, &timeout); err != nil {
		return err
	}
	return unix.Connect(fd, &unix.SockaddrInet4{Port: int(addrPort.Port()), Addr: addrPort.Addr().As4()})
}

func sendDatagram(address string) error {
	connection, err := net.Dial("udp", address)
	if err != nil {
		return err
	}
	defer connection.Close()
	_, err = connection.Write([]byte("probe"))
	return err
}

func runResolve(name string) {
	resolver := &net.Resolver{PreferGo: true}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	addresses, err := resolver.LookupHost(ctx, name)
	if err != nil {
		fmt.Printf("go resolver %s: %v\n", name, err)
		os.Exit(1)
	}
	fmt.Printf("go resolver %s: %s\n", name, strings.Join(addresses, " "))
}

// describe answers "connected" for a nil error, and otherwise the errno name where one is wrapped, then the error.
func describe(err error) string {
	if err == nil {
		return "connected"
	}
	var errno unix.Errno
	if errors.As(err, &errno) {
		return fmt.Sprintf("%s (%v)", unix.ErrnoName(errno), err)
	}
	return err.Error()
}
