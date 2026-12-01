package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caiguanhao/ovopark"
)

func testConsole() *console {
	return &console{in: bufio.NewReader(strings.NewReader("")), out: io.Discard}
}

// testSocketPath returns a short Unix socket path; macOS limits these to about
// 104 bytes, so t.TempDir() paths can be too long.
func testSocketPath(t *testing.T) string {
	t.Helper()
	path := filepath.Join("/tmp", fmt.Sprintf("ovopark-test-%d-%d.sock", os.Getpid(), time.Now().UnixNano()))
	t.Cleanup(func() { _ = os.Remove(path) })
	return path
}

func TestSessionProbeAlive(t *testing.T) {
	var requests atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Write([]byte(`{"bitRate":1}`))
	}))
	defer ts.Close()

	client, err := ovopark.NewClient()
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	dead := startSessionProbe(ctx, client, ts.URL, probeConfig{
		Interval:     10 * time.Millisecond,
		Timeout:      200 * time.Millisecond,
		ConfirmDelay: 5 * time.Millisecond,
		MaxFailures:  2,
	}, nil)

	select {
	case <-dead:
		t.Fatal("probe reported a healthy session as dead")
	case <-time.After(80 * time.Millisecond):
	}
	if requests.Load() < 2 {
		t.Fatalf("expected multiple probe requests, got %d", requests.Load())
	}
}

func TestSessionProbe404TwiceIsDead(t *testing.T) {
	var requests atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.NotFound(w, r)
	}))
	defer ts.Close()

	client, _ := ovopark.NewClient()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	dead := startSessionProbe(ctx, client, ts.URL, probeConfig{
		Interval:     10 * time.Millisecond,
		Timeout:      200 * time.Millisecond,
		ConfirmDelay: 5 * time.Millisecond,
		MaxFailures:  2,
	}, nil)

	select {
	case <-dead:
	case <-time.After(time.Second):
		t.Fatal("probe did not report a 404 session as dead")
	}
	if requests.Load() < 2 {
		t.Fatalf("expected confirmation request, got %d", requests.Load())
	}
}

func TestSessionProbeSingle404IsNotDead(t *testing.T) {
	var requests atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{}`))
	}))
	defer ts.Close()

	client, _ := ovopark.NewClient()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	dead := startSessionProbe(ctx, client, ts.URL, probeConfig{
		Interval:     10 * time.Millisecond,
		Timeout:      200 * time.Millisecond,
		ConfirmDelay: 5 * time.Millisecond,
		MaxFailures:  2,
	}, nil)

	select {
	case <-dead:
		t.Fatal("single 404 should not mark session dead after confirmation")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestSessionProbeConnectionErrors(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	addr := ts.URL
	ts.Close() // make connections fail

	client, _ := ovopark.NewClient()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	dead := startSessionProbe(ctx, client, addr, probeConfig{
		Interval:     10 * time.Millisecond,
		Timeout:      100 * time.Millisecond,
		ConfirmDelay: 5 * time.Millisecond,
		MaxFailures:  2,
	}, nil)

	select {
	case <-dead:
	case <-time.After(time.Second):
		t.Fatal("probe did not report dead after repeated connection errors")
	}
}

func TestSessionProbeUnauthorizedStops(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer ts.Close()

	client, _ := ovopark.NewClient()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	dead := startSessionProbe(ctx, client, ts.URL, probeConfig{
		Interval:     10 * time.Millisecond,
		Timeout:      100 * time.Millisecond,
		ConfirmDelay: 5 * time.Millisecond,
		MaxFailures:  2,
	}, nil)

	select {
	case <-dead:
		t.Fatal("401 should disable probing, not report dead")
	case <-time.After(80 * time.Millisecond):
	}
}

func TestSessionProbeEmptyAddr(t *testing.T) {
	client, _ := ovopark.NewClient()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if dead := startSessionProbe(ctx, client, "", defaultProbeConfig, nil); dead != nil {
		t.Fatal("expected nil channel for empty address")
	}
}

func TestNextDelay(t *testing.T) {
	oldMax := renewMaxDelay
	defer func() { renewMaxDelay = oldMax }()
	renewMaxDelay = 60 * time.Second

	if got := nextDelay(2 * time.Second); got != 4*time.Second {
		t.Errorf("nextDelay(2s) = %s, want 4s", got)
	}
	if got := nextDelay(40 * time.Second); got != 60*time.Second {
		t.Errorf("nextDelay(40s) = %s, want 60s", got)
	}
	if got := nextDelay(60 * time.Second); got != 60*time.Second {
		t.Errorf("nextDelay(60s) = %s, want 60s", got)
	}
}

func TestTokenRefresherDedupe(t *testing.T) {
	var calls atomic.Int32
	tr := &tokenRefresher{
		refresh: func() error { calls.Add(1); return nil },
		save:    func() error { return nil },
		log:     testConsole(),
	}

	failedAt := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := tr.refreshIfStale(failedAt); err != nil {
				t.Errorf("refreshIfStale: %v", err)
			}
		}()
	}
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 refresh, got %d", got)
	}
}

func TestTokenRefresherCooldownAfterFailure(t *testing.T) {
	var calls atomic.Int32
	tr := &tokenRefresher{
		refresh: func() error { calls.Add(1); return errors.New("boom") },
		save:    func() error { return nil },
		log:     testConsole(),
	}

	if err := tr.refreshIfStale(time.Now()); err == nil {
		t.Fatal("expected refresh error")
	}
	if err := tr.refreshIfStale(time.Now()); err != nil {
		t.Fatalf("expected skipped refresh to succeed, got %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected cooldown to suppress second refresh, got %d calls", got)
	}
}

type fakeProcess struct {
	waitCh     chan error
	terminated atomic.Bool
	ipcPath    string
}

func newFakeProcess() *fakeProcess {
	return &fakeProcess{waitCh: make(chan error, 1)}
}

func (p *fakeProcess) IPCSocket() string { return p.ipcPath }

func (p *fakeProcess) exit(err error) {
	p.waitCh <- err
}

func (p *fakeProcess) Wait() error {
	return <-p.waitCh
}

func (p *fakeProcess) Signal(os.Signal) error {
	if p.terminated.CompareAndSwap(false, true) {
		select {
		case p.waitCh <- nil:
		default:
		}
	}
	return nil
}

func (p *fakeProcess) Kill() error {
	return p.Signal(nil)
}

func newTestManager(t *testing.T, log *console) *streamManager {
	t.Helper()
	client, err := ovopark.NewClient()
	if err != nil {
		t.Fatal(err)
	}
	tr := &tokenRefresher{
		refresh: func() error { return nil },
		save:    func() error { return nil },
		log:     log,
	}
	renewer := newStreamRenewer(client, tr, log, false, 2)
	return newStreamManager(renewer, log, false)
}

func shortDelays(t *testing.T) {
	t.Helper()
	oldBase, oldMax, oldHealthy := renewBaseDelay, renewMaxDelay, healthySession
	renewBaseDelay = 10 * time.Millisecond
	renewMaxDelay = 40 * time.Millisecond
	healthySession = time.Millisecond
	t.Cleanup(func() {
		renewBaseDelay, renewMaxDelay, healthySession = oldBase, oldMax, oldHealthy
	})
}

func testPlayback(id int64) *ovopark.PlaybackInfo {
	return &ovopark.PlaybackInfo{DeviceID: id, TLSFLV: "https://example.com/live.flv"}
}

func TestSupervisorRestartsAfterMPVExit(t *testing.T) {
	shortDelays(t)

	m := newTestManager(t, testConsole())
	m.fetch = func(ctx context.Context, id int64) (*ovopark.PlaybackInfo, error) {
		return testPlayback(id), nil
	}

	var launches atomic.Int32
	m.launch = func(geometry, title, url string) (sessionProcess, error) {
		launches.Add(1)
		p := newFakeProcess()
		p.exit(nil)
		return p, nil
	}

	m.start(supervisorConfig{
		device:  ovopark.Device{DeviceID: 1, DeviceName: "cam"},
		prefix:  "[cam]",
		initial: testPlayback(1),
	})

	waitFor(t, time.Second, func() bool { return launches.Load() >= 2 })
	m.stopAll()
}

func TestSupervisorStopKillsProcess(t *testing.T) {
	shortDelays(t)

	m := newTestManager(t, testConsole())
	m.fetch = func(ctx context.Context, id int64) (*ovopark.PlaybackInfo, error) {
		return testPlayback(id), nil
	}

	launched := make(chan *fakeProcess, 1)
	m.launch = func(geometry, title, url string) (sessionProcess, error) {
		p := newFakeProcess()
		select {
		case launched <- p:
		default:
		}
		return p, nil
	}

	m.start(supervisorConfig{
		device:  ovopark.Device{DeviceID: 2, DeviceName: "cam2"},
		prefix:  "[cam2]",
		initial: testPlayback(2),
	})

	var proc *fakeProcess
	select {
	case proc = <-launched:
	case <-time.After(time.Second):
		t.Fatal("mpv was not launched")
	}

	done := make(chan struct{})
	go func() {
		m.stopAll()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stopAll timed out")
	}
	if !proc.terminated.Load() {
		t.Fatal("mpv process was not terminated on shutdown")
	}
}

func TestSupervisorReplacesDuplicateDevice(t *testing.T) {
	shortDelays(t)

	m := newTestManager(t, testConsole())
	m.fetch = func(ctx context.Context, id int64) (*ovopark.PlaybackInfo, error) {
		return testPlayback(id), nil
	}

	launches := make(chan *fakeProcess, 4)
	m.launch = func(geometry, title, url string) (sessionProcess, error) {
		p := newFakeProcess()
		launches <- p
		return p, nil
	}

	cfg := supervisorConfig{
		device:  ovopark.Device{DeviceID: 3, DeviceName: "cam3"},
		prefix:  "[cam3]",
		initial: testPlayback(3),
	}
	m.start(cfg)
	var first *fakeProcess
	select {
	case first = <-launches:
	case <-time.After(time.Second):
		t.Fatal("first mpv was not launched")
	}

	m.start(cfg)
	select {
	case <-launches:
	case <-time.After(2 * time.Second):
		t.Fatal("second mpv was not launched after duplicate start")
	}
	if !first.terminated.Load() {
		t.Fatal("old mpv was not terminated when the device was reopened")
	}

	m.stopAll()
}

func TestSupervisorReloadsViaIPC(t *testing.T) {
	shortDelays(t)

	socketPath := testSocketPath(t)
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	accepted := make(chan net.Conn, 1)
	commands := make(chan map[string]any, 8)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		accepted <- conn
		defer conn.Close()
		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			var msg map[string]any
			if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
				continue
			}
			select {
			case commands <- msg:
			default:
			}
		}
		_ = scanner.Err()
	}()

	m := newTestManager(t, testConsole())
	m.fetch = func(ctx context.Context, id int64) (*ovopark.PlaybackInfo, error) {
		return testPlayback(id), nil // no quality addr => no probe
	}

	proc := newFakeProcess()
	proc.ipcPath = socketPath
	m.launch = func(geometry, title, url string) (sessionProcess, error) {
		return proc, nil
	}

	m.start(supervisorConfig{
		device:  ovopark.Device{DeviceID: 4, DeviceName: "cam4"},
		prefix:  "[cam4]",
		initial: testPlayback(4),
	})

	var conn net.Conn
	select {
	case conn = <-accepted:
	case <-time.After(3 * time.Second):
		t.Fatal("supervisor did not connect to the mpv IPC socket")
	}

	if _, err := conn.Write([]byte(`{"event":"end-file","reason":"error","file_error":"eof"}` + "\n")); err != nil {
		t.Fatal(err)
	}

	deadline := time.After(3 * time.Second)
	found := false
	for !found {
		select {
		case msg := <-commands:
			cmd, _ := msg["command"].([]any)
			if len(cmd) > 0 && cmd[0] == "loadfile" {
				found = true
			}
		case <-deadline:
			t.Fatal("supervisor did not send loadfile via IPC")
		}
	}

	if proc.terminated.Load() {
		t.Fatal("mpv process was terminated instead of reloading in place")
	}

	m.stopAll()
}

func TestSupervisorReloadsOnStalledPlayback(t *testing.T) {
	shortDelays(t)
	oldInterval, oldStall, oldStartup, oldGrace := mpvProgressInterval, mpvStallTimeout, mpvStartupTimeout, mpvReloadGrace
	mpvProgressInterval = 20 * time.Millisecond
	mpvStallTimeout = 80 * time.Millisecond
	mpvStartupTimeout = time.Second
	mpvReloadGrace = 10 * time.Millisecond
	t.Cleanup(func() {
		mpvProgressInterval, mpvStallTimeout, mpvStartupTimeout, mpvReloadGrace = oldInterval, oldStall, oldStartup, oldGrace
	})

	socketPath := testSocketPath(t)
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	reloads := make(chan struct{}, 8)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		scanner := bufio.NewScanner(conn)
		queries := 0
		for scanner.Scan() {
			var msg struct {
				Command   []any `json:"command"`
				RequestID int64 `json:"request_id"`
			}
			if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
				continue
			}
			if len(msg.Command) == 0 {
				continue
			}
			switch msg.Command[0] {
			case "get_property":
				queries++
				// Advance once, then freeze: playback started and then stalled.
				pos := 0.5
				if queries == 1 {
					pos = 0.0
				}
				fmt.Fprintf(conn, `{"request_id":%d,"data":%v,"error":"success"}`+"\n", msg.RequestID, pos)
			case "loadfile":
				select {
				case reloads <- struct{}{}:
				default:
				}
			}
		}
		_ = scanner.Err()
	}()

	var logBuf bytes.Buffer
	log := &console{in: bufio.NewReader(strings.NewReader("")), out: &logBuf}
	m := newTestManager(t, log)
	m.fetch = func(ctx context.Context, id int64) (*ovopark.PlaybackInfo, error) {
		return testPlayback(id), nil
	}

	proc := newFakeProcess()
	proc.ipcPath = socketPath
	m.launch = func(geometry, title, url string) (sessionProcess, error) {
		return proc, nil
	}

	m.start(supervisorConfig{
		device:  ovopark.Device{DeviceID: 5, DeviceName: "cam5"},
		prefix:  "[cam5]",
		initial: testPlayback(5),
	})

	select {
	case <-reloads:
	case <-time.After(3 * time.Second):
		t.Fatal("stalled playback did not trigger an IPC reload")
	}
	if proc.terminated.Load() {
		t.Fatal("mpv process was terminated instead of reloading in place")
	}

	m.stopAll()

	logs := logBuf.String()
	if !strings.Contains(logs, "画面停滞") {
		t.Fatalf("expected stall trigger in logs, got:\n%s", logs)
	}
	if strings.Contains(logs, "⚠️ ，") {
		t.Fatalf("reload was triggered with an empty reason:\n%s", logs)
	}
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met within timeout")
}
