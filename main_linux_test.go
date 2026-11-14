package main

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestResolveMouseClickBackendRequiresHealthyYdotoolDaemon(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	t.Setenv("DISPLAY", ":0")

	socketPath := filepath.Join(t.TempDir(), "ydotool.sock")
	t.Setenv("YDOTOOL_SOCKET", socketPath)

	listenConfig := &net.ListenConfig{}

	listener, err := listenConfig.ListenPacket(context.Background(), "unixgram", socketPath)
	if err != nil {
		t.Fatalf("listen on test ydotool socket: %v", err)
	}
	defer listener.Close()

	backend, err := resolveMouseClickBackend(mouseBackendAuto, installedMouseToolPath)
	if err != nil {
		t.Fatalf("resolve backend: %v", err)
	}

	if backend != mouseBackendYdotool {
		t.Fatalf("unexpected backend: got %q want %q", backend, mouseBackendYdotool)
	}
}

func TestResolveMouseScrollBackendUsesHealthyYdotoolOnWayland(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	t.Setenv("DISPLAY", ":0")

	socketPath := filepath.Join(t.TempDir(), "ydotool.sock")
	t.Setenv("YDOTOOL_SOCKET", socketPath)

	listenConfig := &net.ListenConfig{}

	listener, err := listenConfig.ListenPacket(context.Background(), "unixgram", socketPath)
	if err != nil {
		t.Fatalf("listen on test ydotool socket: %v", err)
	}
	defer listener.Close()

	backend, err := resolveMouseScrollBackend(mouseBackendAuto, installedMouseToolPath)
	if err != nil {
		t.Fatalf("resolve backend: %v", err)
	}

	if backend != mouseBackendYdotool {
		t.Fatalf("unexpected backend: got %q want %q", backend, mouseBackendYdotool)
	}
}

func TestLaunchCommandReapsFastExitingChild(t *testing.T) {
	cmd, err := launchCommand([]string{"sh", "-c", "exit 0"})
	if err != nil {
		t.Fatalf("launch command: %v", err)
	}

	if cmd.Stdin != nil || cmd.Stdout != nil || cmd.Stderr != nil {
		t.Fatalf(
			"expected detached child streams, got stdin=%T stdout=%T stderr=%T",
			cmd.Stdin,
			cmd.Stdout,
			cmd.Stderr,
		)
	}

	waitForLinuxProcessReaped(t, cmd.Process.Pid, 500*time.Millisecond)
}

func TestCleanupStartedCommandsTerminatesStartedProcesses(t *testing.T) {
	cmd, err := launchCommand([]string{"sh", "-c", "sleep 10"})
	if err != nil {
		t.Fatalf("launch command: %v", err)
	}

	cleanupStartedCommands([]*exec.Cmd{cmd})

	waitForLinuxProcessReaped(t, cmd.Process.Pid, 2*time.Second)
}

func waitForLinuxProcessReaped(t *testing.T, pid int, timeout time.Duration) {
	t.Helper()

	procPath := "/proc/" + strconv.Itoa(pid)

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(procPath); errors.Is(err, os.ErrNotExist) {
			return
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("expected child process to be reaped, process still exists for pid %d", pid)
}

func TestLaunchTimeoutUnloadsStartedScript(t *testing.T) {
	server := newLaunchBus(t)

	layout := filepath.Join(t.TempDir(), "layout.json")

	data := `{"timeout":"10ms","presets":[{"app":"org.example.App","command":["true"],` +
		`"geometry":{"x":0,"y":0,"width":100,"height":100}}]}`
	if err := os.WriteFile(layout, []byte(data), 0o600); err != nil {
		t.Fatalf("write layout: %v", err)
	}

	oldTimeout := launchTimeoutFlag
	launchTimeoutFlag = ""

	t.Cleanup(func() { launchTimeoutFlag = oldTimeout })

	err := runLaunch(launchCmd, []string{layout})
	if !errors.Is(err, errNoPlacementCallbackReceived) {
		t.Fatalf("expected placement timeout, got %v", err)
	}

	server.mu.Lock()
	defer server.mu.Unlock()

	if server.loads != 1 || len(server.loaded) != 0 {
		t.Fatalf(
			"loaded %d scripts; %d remain after failed launch",
			server.loads,
			len(server.loaded),
		)
	}

	scripts, err := readScriptMarkers()
	if err != nil {
		t.Fatalf("read tracking markers: %v", err)
	}

	if len(scripts) != 0 {
		t.Fatalf("tracking markers remain after failed launch: %+v", scripts)
	}
}

type launchBus struct {
	mu     sync.Mutex
	loaded map[string]bool
	loads  int
}

func startPrivateBus(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	socketName := filepath.Base(filepath.Dir(dir))
	cmd := exec.CommandContext(
		t.Context(),
		"dbus-daemon",
		"--session",
		"--nofork",
		"--print-address=1",
		"--address=unix:abstract=kwinl-test-"+socketName,
	)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("open bus address pipe: %v", err)
	}

	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		t.Fatalf("start private bus: %v", err)
	}

	t.Cleanup(func() {
		if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Errorf("stop private bus: %v", err)
		}

		if err := cmd.Wait(); err != nil {
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != -1 {
				t.Errorf("wait for private bus: %v", err)
			}
		}
	})

	address, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("read bus address: %v", err)
	}

	address = strings.TrimSpace(address)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", address)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("TMPDIR", dir)

	return address
}

func newLaunchBus(t *testing.T) *launchBus {
	t.Helper()

	address := startPrivateBus(t)

	conn, err := dbus.Connect(address)
	if err != nil {
		t.Fatalf("connect private bus: %v", err)
	}

	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Errorf("close private bus connection: %v", err)
		}
	})

	reply, err := conn.RequestName(dbusDestination, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("own fake KWin service: %v, reply %d", err, reply)
	}

	server := &launchBus{loaded: make(map[string]bool)}
	if err := conn.ExportMethodTable(map[string]any{
		"loadScript":   server.loadScript,
		"unloadScript": server.unloadScript,
	}, dbus.ObjectPath(dbusScriptingPath), dbusScriptingIface); err != nil {
		t.Fatalf("export fake KWin scripting service: %v", err)
	}

	if err := conn.ExportMethodTable(map[string]any{
		"run": func() *dbus.Error { return nil },
	}, dbus.ObjectPath(scriptObjectPrefix+"1"), dbusScriptIface); err != nil {
		t.Fatalf("export fake KWin script: %v", err)
	}

	return server
}

func (s *launchBus) loadScript(path string, name string) (int32, *dbus.Error) {
	if _, err := os.ReadFile(path); err != nil {
		return 0, dbus.MakeFailedError(err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.loaded[name] = true
	s.loads++

	return 1, nil
}

func (s *launchBus) unloadScript(name string) *dbus.Error {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.loaded, name)

	return nil
}

func TestWriteCaptureOutputPreservesFileOnPartialWrite(t *testing.T) {
	if path := os.Getenv("TEST_CAPTURE_PATH"); path != "" {
		signal.Ignore(syscall.SIGXFSZ)

		var limit syscall.Rlimit
		if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
			t.Fatal(err)
		}

		limit.Cur = 8
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
			t.Fatal(err)
		}

		err := writeCaptureOutput(
			path,
			[]byte(
				`{"version":1,"presets":[{"app":"org.example.App","command":["true"],`+
					`"geometry":{"x":0,"y":0,"width":1,"height":1}}]}`,
			),
		)
		if !errors.Is(err, syscall.EFBIG) {
			t.Fatalf("expected file-size write failure, got %v", err)
		}

		return
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "layout.json")

	original := []byte(
		`{"version":1,"presets":[{"app":"org.example.App","command":["true"],` +
			`"geometry":{"x":0,"y":0,"width":100,"height":100}}]}`,
	)
	if err := os.WriteFile(path, original, 0o640); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(
		t.Context(),
		os.Args[0],
		"-test.run=^TestWriteCaptureOutputPreservesFileOnPartialWrite$",
	)

	cmd.Env = append(os.Environ(), "TEST_CAPTURE_PATH="+path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run limited writer: %v\n%s", err, out)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if string(got) != string(original) {
		t.Fatalf("failed capture changed saved layout: got %q want %q", got, original)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 1 || entries[0].Name() != "layout.json" {
		t.Fatalf("temporary capture files remain: %v", entries)
	}
}
