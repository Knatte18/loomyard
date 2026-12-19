// sshdinit_linux.go serves the two helper roles of the sshd container: its init and the proxy that reaches it.

package farmstart

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/unix"

	"github.com/Knatte18/lymnet/internal/links"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/spawn"
)

const (
	// sshdInitRole is the role of the first process of the sshd container.
	sshdInitRole = "sshd-init"
	// sshdConnectRole is the role that joins its standard streams to a connection into the container.
	sshdConnectRole = "sshd-connect"

	// mappedArgument marks the init that runs as root of its namespace.
	mappedArgument = "mapped"
	// dialedReply answers a connection request the container served.
	dialedReply = "ok"
	// containerFiles is the container's directory of the test binary and the files the test names.
	containerFiles = "/opt/lymnet-test"
	// containerBinary is the name of the test binary in containerFiles.
	containerBinary = "testbin"
	// oldRootName is where the host's root lies between the pivot and its unmount.
	oldRootName = ".old"
)

// The descriptors the starter hands the init.
const (
	holdDescriptor   = 3
	listenDescriptor = 4
	readyDescriptor  = 5
)

// The users and groups of the container, which holds no account of the host.
const (
	passwdText = "root:x:0:0::/root:/bin/sh\n" +
		"sshd:x:100:65534::/run/sshd:/usr/sbin/nologin\n" +
		netdirs.FarmUserName + ":x:1000:1000::" + netdirs.FarmInstallDir + ":/bin/sh\n" +
		"nobody:x:65534:65534::/nonexistent:/usr/sbin/nologin\n"
	groupText    = "root:x:0:\n" + netdirs.FarmUserName + ":x:1000:\nnogroup:x:65534:\n"
	shadowText   = "root:*:19000:0:99999:7:::\n" + netdirs.FarmUserName + ":*:19000:0:99999:7:::\n"
	nsswitchText = "passwd: files\ngroup: files\nshadow: files\nhosts: files\n"
	sshdConfig   = "Include /etc/ssh/sshd_config.d/*.conf\n" +
		"HostKey /etc/ssh/host_key\n" +
		"PidFile none\n" +
		"UsePAM no\n" +
		"PasswordAuthentication no\n" +
		"KbdInteractiveAuthentication no\n"
)

// sshdContainer is what the starter writes for the container's init.
type sshdContainer struct {
	SSHD SSHD
	// Root is the host directory the container's root is mounted on.
	Root string
}

func init() {
	helperRoles[sshdInitRole] = serveSSHDInit
	helperRoles[sshdConnectRole] = serveSSHDConnect
}

// serveSSHDConnect joins the standard streams to the address args[1] in the container that listens on args[0].
func serveSSHDConnect(args []string) int {
	conn, err := dialThrough(args[0], args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer conn.Close()
	go func() {
		_, _ = io.Copy(conn, os.Stdin)
		closeWrite(conn)
	}()
	_, _ = io.Copy(os.Stdout, conn)
	return 0
}

// closeWrite ends the writing side of conn and leaves its reading side open.
func closeWrite(conn net.Conn) {
	if half, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = half.CloseWrite()
	}
}

// serveSSHDInit runs the container's init over the configuration file args[0] names.
// It returns only on a failure, since the starter's end of the held pipe ends the process.
func serveSSHDInit(args []string) int {
	if err := runSSHDInit(args); err != nil {
		fmt.Fprintln(os.Stderr, "farmstart: sshd container:", err)
	}
	return 1
}

// runSSHDInit waits until the starter has mapped the namespace's ids, then builds the root and serves.
func runSSHDInit(args []string) error {
	if len(args) == 1 {
		if _, err := syscall.Read(holdDescriptor, make([]byte, 1)); err != nil {
			return fmt.Errorf("wait for the id mapping: %w", err)
		}
		// The first exec ran with no mapped id and lost every capability; this one runs as root of the namespace.
		return syscall.Exec("/proc/self/exe", []string{os.Args[0], args[0], mappedArgument}, os.Environ())
	}
	for _, descriptor := range []int{holdDescriptor, listenDescriptor, readyDescriptor} {
		syscall.CloseOnExec(descriptor)
	}
	go func() {
		// Nothing more is written, so the read returns once the starter is gone.
		_, _ = syscall.Read(holdDescriptor, make([]byte, 1))
		os.Exit(0)
	}()

	data, err := os.ReadFile(args[0])
	if err != nil {
		return fmt.Errorf("read the configuration: %w", err)
	}
	var container sshdContainer
	if err := json.Unmarshal(data, &container); err != nil {
		return fmt.Errorf("decode the configuration: %w", err)
	}
	listener, err := net.FileListener(os.NewFile(listenDescriptor, "listener"))
	if err != nil {
		return fmt.Errorf("take the listening socket: %w", err)
	}
	if err := buildRoot(container); err != nil {
		return fmt.Errorf("build the root: %w", err)
	}
	if err := bringLoopbackUp(); err != nil {
		return fmt.Errorf("bring the loopback up: %w", err)
	}
	if err := keepEphemeralPortsAbovePeerPorts(); err != nil {
		return fmt.Errorf("move the ephemeral ports above the peer ports: %w", err)
	}
	if err := startSSHDaemon(container.SSHD.Settings); err != nil {
		return err
	}
	ready := os.NewFile(readyDescriptor, "ready")
	if _, err := ready.Write([]byte{0}); err != nil {
		return fmt.Errorf("report ready: %w", err)
	}
	ready.Close()
	return serveDials(listener)
}

// startSSHDaemon starts sshd and returns once it answers on the port settings name.
func startSSHDaemon(settings string) error {
	var port string
	for line := range strings.Lines(settings) {
		if value, found := strings.CutPrefix(line, "Port "); found {
			port = strings.TrimSpace(value)
		}
	}
	cmd := spawn.Command(context.Background(), sshdProgram, "-D", "-e", "-f", "/etc/ssh/sshd_config")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := spawn.Start(cmd, "farmstart: sshd"); err != nil {
		return fmt.Errorf("start sshd: %w", err)
	}
	deadline := time.Now().Add(sshdStartBound)
	for ; ; time.Sleep(10 * time.Millisecond) {
		conn, err := net.Dial("tcp", "127.0.0.1:"+port)
		if err == nil {
			return conn.Close()
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("sshd does not answer on port %q: %w", port, err)
		}
	}
}

// serveDials connects each caller of listener to the TCP address its first line names.
func serveDials(listener net.Listener) error {
	for {
		caller, err := listener.Accept()
		if err != nil {
			return fmt.Errorf("accept a caller: %w", err)
		}
		go func() {
			defer caller.Close()
			address, err := readLine(caller)
			if err != nil {
				return
			}
			target, err := net.Dial("tcp", address)
			if err != nil {
				fmt.Fprintln(caller, err)
				return
			}
			defer target.Close()
			fmt.Fprintln(caller, dialedReply)
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = io.Copy(target, caller)
				closeWrite(target)
			}()
			_, _ = io.Copy(caller, target)
			closeWrite(caller)
			<-done
		}()
	}
}

// buildRoot mounts the container's root on a tmpfs, fills it and makes it the process's root.
func buildRoot(container sshdContainer) error {
	root := container.Root
	syscall.Umask(0o022)
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("make the mounts private: %w", err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	if err := unix.Mount("tmpfs", root, "tmpfs", 0, "mode=755"); err != nil {
		return fmt.Errorf("mount the root: %w", err)
	}
	install := path.Join(netdirs.FarmInstallDir, netdirs.FarmServerName)
	for _, dir := range []string{
		"usr", "proc", "dev", "tmp", "etc/ssh/sshd_config.d", "run/sshd", netdirs.FarmInstallDir + "/.ssh", containerFiles, oldRootName,
	} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			return err
		}
	}
	if err := os.Chmod(filepath.Join(root, "tmp"), os.ModeSticky|0o777); err != nil {
		return err
	}
	if err := mountHostParts(root); err != nil {
		return err
	}
	if err := installLogin(root, container.SSHD.Login, container.SSHD.KeysCommand); err != nil {
		return err
	}
	for target, source := range container.SSHD.Binds {
		mountPoint := filepath.Join(root, target)
		if err := os.MkdirAll(mountPoint, 0o755); err != nil {
			return err
		}
		if err := unix.Mount(source, mountPoint, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
			return fmt.Errorf("bind %s at %s: %w", source, target, err)
		}
	}

	_, hostKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fmt.Errorf("make a host key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(hostKey, "")
	if err != nil {
		return fmt.Errorf("encode the host key: %w", err)
	}
	loaderCache, err := os.ReadFile("/etc/ld.so.cache")
	if err != nil {
		return fmt.Errorf("read the loader cache: %w", err)
	}
	// The script gives the server the role and the flags, since sshd hands it none of the test's environment.
	entry := "#!/bin/sh\n" + RoleEnv + "=" + farmRole + "\nexport " + RoleEnv + "\nexec " +
		path.Join(containerFiles, containerBinary) + ` "$@"`
	for _, flag := range container.SSHD.EntryFlags {
		entry += " " + shellWord(flag)
	}
	for _, file := range []struct {
		name string
		data []byte
		mode fs.FileMode
	}{
		{"etc/passwd", []byte(passwdText), 0o644},
		{"etc/group", []byte(groupText), 0o644},
		{"etc/shadow", []byte(shadowText), 0o600},
		{"etc/nsswitch.conf", []byte(nsswitchText), 0o644},
		{"etc/ld.so.cache", loaderCache, 0o644},
		{"etc/ssh/host_key", pem.EncodeToMemory(block), 0o600},
		{"etc/ssh/sshd_config", []byte(sshdConfig), 0o644},
		{"etc/ssh/sshd_config.d/10-lymfarm.conf", []byte(container.SSHD.Settings), 0o644},
		{netdirs.FarmInstallDir + "/.ssh/authorized_keys", []byte(container.SSHD.AuthorizedKeys), 0o644},
		{install, []byte(entry + "\n"), 0o755},
	} {
		if err := os.WriteFile(filepath.Join(root, file.name), file.data, file.mode); err != nil {
			return err
		}
	}
	// The test binary's own directory on the host is closed to a mapped subordinate id, so lymfarm runs a copy.
	if err := copyInto("/proc/self/exe", filepath.Join(root, containerFiles, containerBinary), 0o755); err != nil {
		return err
	}
	for name, source := range container.SSHD.Files {
		if err := copyInto(source, filepath.Join(root, containerFiles, name), 0o644); err != nil {
			return err
		}
	}

	if err := unix.PivotRoot(root, filepath.Join(root, oldRootName)); err != nil {
		return fmt.Errorf("pivot to the root: %w", err)
	}
	if err := os.Chdir("/"); err != nil {
		return err
	}
	if err := unix.Unmount("/"+oldRootName, unix.MNT_DETACH); err != nil {
		return fmt.Errorf("unmount the host's root: %w", err)
	}
	return nil
}

// mountHostParts gives the root at root the host's programs and libraries, a fresh proc and the devices sshd opens.
// The root's /usr is a tmpfs of the container's own, which binds the host's /usr subdirectories:
// sshd refuses an authorized keys command below a directory that root does not own,
// and the host's /usr shows as unmapped in the container.
// The host's /usr/local stays out, since the login directory is made there.
func mountHostParts(root string) error {
	bind := func(source string) error {
		if err := unix.Mount(source, filepath.Join(root, source), "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
			return fmt.Errorf("bind %s: %w", source, err)
		}
		return nil
	}
	if err := unix.Mount("tmpfs", filepath.Join(root, "usr"), "tmpfs", 0, "mode=755"); err != nil {
		return fmt.Errorf("mount the root's /usr: %w", err)
	}
	usrEntries, err := os.ReadDir("/usr")
	if err != nil {
		return err
	}
	for _, entry := range usrEntries {
		source := filepath.Join("/usr", entry.Name())
		switch {
		case entry.Name() == "local":
		case entry.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(source)
			if err != nil {
				return err
			}
			if err := links.Create(filepath.Join(root, source), target); err != nil {
				return err
			}
		case entry.IsDir():
			if err := os.Mkdir(filepath.Join(root, source), 0o755); err != nil {
				return err
			}
			if err := bind(source); err != nil {
				return err
			}
		}
	}
	for _, dir := range []string{"/bin", "/sbin", "/lib", "/lib64"} {
		info, err := os.Lstat(dir)
		switch {
		case os.IsNotExist(err):
			continue
		case err != nil:
			return err
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(dir)
			if err != nil {
				return err
			}
			if err := links.Create(filepath.Join(root, dir), target); err != nil {
				return err
			}
		default:
			if err := os.Mkdir(filepath.Join(root, dir), 0o755); err != nil {
				return err
			}
			if err := bind(dir); err != nil {
				return err
			}
		}
	}
	if err := unix.Mount("proc", filepath.Join(root, "proc"), "proc", 0, ""); err != nil {
		return fmt.Errorf("mount proc: %w", err)
	}
	for _, device := range []string{"/dev/null", "/dev/zero", "/dev/full", "/dev/random", "/dev/urandom", "/dev/tty"} {
		if err := os.WriteFile(filepath.Join(root, device), nil, 0o644); err != nil {
			return err
		}
		if err := bind(device); err != nil {
			return err
		}
	}
	return nil
}

// installLogin writes login and keysCommand into the login directory under the directory root.
// The first is the farm user's login, the second sshd's authorized keys command.
// Each is left out when empty, and both are left out together with the login directory.
// Both files are root-owned, as are the directories above them.
func installLogin(root, login, keysCommand string) error {
	if login == "" && keysCommand == "" {
		return nil
	}
	parent := filepath.Join(root, path.Dir(netdirs.FarmLoginDir))
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	if err := unix.Mount("tmpfs", parent, "tmpfs", 0, "mode=755"); err != nil {
		return fmt.Errorf("mount the login's parent directory: %w", err)
	}
	dir := filepath.Join(root, netdirs.FarmLoginDir)
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	for _, file := range []struct{ name, text string }{{netdirs.FarmLoginName, login}, {netdirs.FarmKeysName, keysCommand}} {
		if file.text == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, file.name), []byte(file.text), 0o755); err != nil {
			return err
		}
	}
	return nil
}

// copyInto copies the file at source to the new file target with mode.
func copyInto(source, target string, mode fs.FileMode) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// keepEphemeralPortsAbovePeerPorts moves the local ports the process's network namespace picks for an outgoing connection
// above the pinned peer ports.
// A proxied connection to sshd otherwise may take a peer port as its own,
// and a remote forward that sshd binds on that port then fails as already in use.
func keepEphemeralPortsAbovePeerPorts() error {
	portRange := fmt.Sprintf("%d 60999\n", netdirs.PeerPortLast+1)
	return os.WriteFile("/proc/sys/net/ipv4/ip_local_port_range", []byte(portRange), 0o644)
}

// bringLoopbackUp sets the loopback interface of the process's network namespace up.
func bringLoopbackUp() error {
	socket, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(socket)
	request, err := unix.NewIfreq("lo")
	if err != nil {
		return err
	}
	if err := unix.IoctlIfreq(socket, unix.SIOCGIFFLAGS, request); err != nil {
		return err
	}
	request.SetUint16(request.Uint16() | unix.IFF_UP | unix.IFF_RUNNING)
	return unix.IoctlIfreq(socket, unix.SIOCSIFFLAGS, request)
}
