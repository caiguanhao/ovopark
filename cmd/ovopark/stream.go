package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/caiguanhao/ovopark"
)

// Tunables. These are variables (not constants) so tests can shorten them.
var (
	renewBaseDelay       = 2 * time.Second
	renewMaxDelay        = 60 * time.Second
	healthySession       = 60 * time.Second
	mpvTerminateGrace    = 3 * time.Second
	shutdownGrace        = 5 * time.Second
	tokenRefreshCooldown = 60 * time.Second
	probeRenewWindow     = 2 * time.Minute
	mpvProgressInterval  = 5 * time.Second
	mpvStallTimeout      = 25 * time.Second
	mpvStartupTimeout    = 60 * time.Second
	mpvReloadGrace       = 2 * time.Second
	maxStallTimeout      = 5 * time.Minute
)

const (
	probeRenewLimit = 3
	longPushTTL     = 8 * time.Hour
)

var errSessionExpired = errors.New("media session expired")

// console serializes terminal output and keeps the interactive prompt usable
// while background supervisors print status messages.
type console struct {
	mu     sync.Mutex
	in     *bufio.Reader
	out    io.Writer
	prompt string
}

func newConsole() *console {
	return &console{in: bufio.NewReader(os.Stdin), out: os.Stdout}
}

// printf prints ordinary output.
func (c *console) printf(format string, args ...any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fmt.Fprintf(c.out, format, args...)
}

// ask prints a prompt and reads one line. It releases the lock while waiting
// for input so logf can print and redraw the prompt.
func (c *console) ask(prompt string, args ...any) (string, bool) {
	text := fmt.Sprintf(prompt, args...)
	c.mu.Lock()
	fmt.Fprint(c.out, text)
	c.prompt = text
	c.mu.Unlock()

	line, err := c.in.ReadString('\n')

	c.mu.Lock()
	c.prompt = ""
	c.mu.Unlock()

	if err != nil && line == "" {
		return "", false
	}
	return strings.TrimSpace(line), true
}

// confirm asks a yes/no question; empty input means yes.
func (c *console) confirm(prompt string, args ...any) bool {
	line, ok := c.ask(prompt+" (Y/n): ", args...)
	if !ok {
		return false
	}
	line = strings.ToLower(line)
	return line == "" || line == "y" || line == "yes"
}

// logf prints a timestamped background status line. If a prompt is currently
// displayed it is redrawn afterwards.
func (c *console) logf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.prompt != "" {
		fmt.Fprintln(c.out)
	}
	fmt.Fprintf(c.out, "[%s] %s\n", time.Now().Format("15:04:05"), msg)
	if c.prompt != "" {
		fmt.Fprint(c.out, c.prompt)
	}
}

// tokenRefresher refreshes and persists the auth ticket, deduplicating
// concurrent requests from multiple supervisors.
type tokenRefresher struct {
	mu          sync.Mutex
	refresh     func() error
	save        func() error
	log         *console
	lastOK      time.Time
	lastAttempt time.Time
}

func newTokenRefresher(client *ovopark.Client, tokenFile string, info *ovopark.UserInfo, log *console) *tokenRefresher {
	return &tokenRefresher{
		refresh: client.RefreshToken,
		save: func() error {
			if info == nil {
				return nil
			}
			return client.SaveToken(tokenFile, info)
		},
		log: log,
	}
}

// refreshIfStale refreshes the ticket at most once for requests that failed at
// failedAt. It skips when another goroutine already refreshed after that time
// or when a refresh was attempted within the cooldown window.
func (t *tokenRefresher) refreshIfStale(failedAt time.Time) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.lastOK.After(failedAt) {
		return nil
	}
	if !t.lastAttempt.IsZero() && time.Since(t.lastAttempt) < tokenRefreshCooldown {
		return nil
	}
	t.lastAttempt = time.Now()

	if err := t.refresh(); err != nil {
		return err
	}
	t.lastOK = time.Now()

	if err := t.save(); err != nil && t.log != nil {
		t.log.logf("[token] ⚠️ 保存刷新后的 token 失败: %v", err)
	}
	return nil
}

// streamRenewer acquires playback URLs, refreshing the token once when an API
// call fails.
type streamRenewer struct {
	client      *ovopark.Client
	tokens      *tokenRefresher
	log         *console
	longPush    bool
	longPushOff atomic.Bool
	sem         chan struct{}
}

func newStreamRenewer(client *ovopark.Client, tokens *tokenRefresher, log *console, longPush bool, maxConcurrent int) *streamRenewer {
	if maxConcurrent < 1 {
		maxConcurrent = 1
	}
	return &streamRenewer{
		client:   client,
		tokens:   tokens,
		log:      log,
		longPush: longPush,
		sem:      make(chan struct{}, maxConcurrent),
	}
}

func (r *streamRenewer) getPlaybackURL(ctx context.Context, deviceID int64) (*ovopark.PlaybackInfo, error) {
	select {
	case r.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-r.sem }()

	failedAt := time.Now()
	playback, err := r.fetch(deviceID)
	if err == nil {
		return playback, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	if refreshErr := r.tokens.refreshIfStale(failedAt); refreshErr != nil {
		return nil, fmt.Errorf("%w (刷新 token 失败: %v)", err, refreshErr)
	}
	return r.fetch(deviceID)
}

func (r *streamRenewer) fetch(deviceID int64) (*ovopark.PlaybackInfo, error) {
	if !r.longPush || r.longPushOff.Load() {
		return r.client.GetPlaybackURL(deviceID)
	}

	playback, err := r.client.GetPlaybackURLWithOptions(deviceID, ovopark.PlaybackOptions{
		Permanent: true,
		Timeout:   time.Now().Add(longPushTTL).Unix(),
	})
	if err == nil {
		return playback, nil
	}

	// Fall back to the plain request. Only disable long-push when the plain
	// request succeeds, so transient network errors do not turn it off forever.
	plain, plainErr := r.client.GetPlaybackURL(deviceID)
	if plainErr != nil {
		return nil, err
	}
	if r.longPushOff.CompareAndSwap(false, true) && r.log != nil {
		r.log.logf("[长推] ⚠️ 服务端未接受 permanent/timeout 参数，已回退普通模式")
	}
	return plain, nil
}

// probeConfig controls media-session liveness probing via networkQualityQryAddr.
type probeConfig struct {
	Interval     time.Duration
	Timeout      time.Duration
	ConfirmDelay time.Duration
	MaxFailures  int
}

var defaultProbeConfig = probeConfig{
	Interval:     10 * time.Second,
	Timeout:      5 * time.Second,
	ConfirmDelay: 2 * time.Second,
	MaxFailures:  2,
}

// startSessionProbe returns a channel that is closed once the media session is
// considered dead. An empty addr returns nil, which disables the select case.
func startSessionProbe(ctx context.Context, client *ovopark.Client, addr string, cfg probeConfig, logf func(string, ...any)) <-chan struct{} {
	if addr == "" {
		return nil
	}

	dead := make(chan struct{})
	go func() {
		ticker := time.NewTicker(cfg.Interval)
		defer ticker.Stop()

		failures := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}

			status, err := probeOnce(ctx, client, addr, cfg.Timeout)
			if ctx.Err() != nil {
				return
			}

			switch {
			case err != nil:
				failures++
				if failures >= cfg.MaxFailures {
					close(dead)
					return
				}
			case status >= 200 && status < 300:
				failures = 0
			case status == 404 || status == 410:
				// Confirm before acting: avoid restarting a healthy stream on
				// a single spurious 404.
				select {
				case <-ctx.Done():
					return
				case <-time.After(cfg.ConfirmDelay):
				}
				confirmStatus, confirmErr := probeOnce(ctx, client, addr, cfg.Timeout)
				if ctx.Err() != nil {
					return
				}
				if confirmErr == nil && (confirmStatus == 404 || confirmStatus == 410) {
					close(dead)
					return
				}
			case status == 401 || status == 403:
				if logf != nil {
					logf("⚠️ 网络质量接口返回 %d，已停用会话探测（改用 mpv 超时兜底）", status)
				}
				return
			default:
				// Ambiguous status; keep polling.
			}
		}
	}()
	return dead
}

func probeOnce(ctx context.Context, client *ovopark.Client, addr string, timeout time.Duration) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return client.GetNetworkQuality(ctx, addr)
}

// probeWatcher owns a session probe and its cancel function, so the probe can
// be stopped and replaced when the stream is reloaded.
type probeWatcher struct {
	cancel context.CancelFunc
	dead   <-chan struct{}
}

func newProbeWatcher(parent context.Context, client *ovopark.Client, addr string, cfg probeConfig, logf func(string, ...any)) *probeWatcher {
	ctx, cancel := context.WithCancel(parent)
	return &probeWatcher{cancel: cancel, dead: startSessionProbe(ctx, client, addr, cfg, logf)}
}

func (p *probeWatcher) Stop() {
	if p == nil {
		return
	}
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
}

// sessionProcess abstracts an mpv process for tests.
type sessionProcess interface {
	Wait() error
	Signal(os.Signal) error
	Kill() error
	// IPCSocket returns the mpv IPC socket path, or "" when unavailable.
	IPCSocket() string
}

type execProcess struct {
	cmd     *exec.Cmd
	ipcPath string
}

func (p *execProcess) Wait() error {
	err := p.cmd.Wait()
	if p.ipcPath != "" {
		_ = os.Remove(p.ipcPath)
	}
	return err
}

func (p *execProcess) Signal(sig os.Signal) error { return p.cmd.Process.Signal(sig) }
func (p *execProcess) Kill() error                { return p.cmd.Process.Kill() }
func (p *execProcess) IPCSocket() string          { return p.ipcPath }

// mpvMessage is a JSON IPC message or event emitted by mpv.
type mpvMessage struct {
	Event     string `json:"event"`
	Reason    string `json:"reason"`
	FileError string `json:"file_error"`
	RequestID int64  `json:"request_id"`
	Error     string `json:"error"`
	Data      any    `json:"data"`
}

// mpvIPC is a minimal mpv JSON IPC client over a Unix socket.
type mpvIPC struct {
	conn      net.Conn
	mu        sync.Mutex
	nextID    int64
	messages  chan mpvMessage
	closeOnce sync.Once
}

// connectMPVIPC waits for mpv to create its socket, then connects.
func connectMPVIPC(path string, timeout time.Duration) *mpvIPC {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("unix", path, 100*time.Millisecond)
		if err == nil {
			ipc := &mpvIPC{conn: conn, messages: make(chan mpvMessage, 32)}
			go ipc.readLoop()
			return ipc
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil
}

func (c *mpvIPC) readLoop() {
	defer close(c.messages)
	scanner := bufio.NewScanner(c.conn)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		var msg mpvMessage
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			continue
		}
		select {
		case c.messages <- msg:
		default:
			// Events are advisory; drop when the buffer is full.
		}
	}
	_ = scanner.Err()
}

func (c *mpvIPC) Events() <-chan mpvMessage { return c.messages }

func (c *mpvIPC) send(command ...any) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	id := c.nextID
	payload, err := json.Marshal(map[string]any{
		"command":    command,
		"request_id": id,
	})
	if err != nil {
		return 0, err
	}
	payload = append(payload, '\n')
	_, err = c.conn.Write(payload)
	return id, err
}

// LoadFile replaces the current stream in the same mpv process/window.
func (c *mpvIPC) LoadFile(url string) error {
	_, err := c.send("loadfile", url, "replace")
	return err
}

// GetProperty issues an async property query and returns its request ID.
func (c *mpvIPC) GetProperty(name string) (int64, error) {
	return c.send("get_property", name)
}

func (c *mpvIPC) Close() {
	c.closeOnce.Do(func() { _ = c.conn.Close() })
}

// startMPV launches mpv for a live FLV URL. keep-open keeps the window alive
// when the stream ends so the supervisor can swap in a new URL via IPC without
// closing the window. network-timeout converts an open-but-silent connection
// into an end-file event. mpv's stderr is forwarded for diagnostics.
func startMPV(geometry, title, url string) (sessionProcess, error) {
	socketPath := filepath.Join(os.TempDir(), fmt.Sprintf("ovopark-mpv-%d-%d.sock", os.Getpid(), time.Now().UnixNano()))
	args := []string{
		"--mute=yes",
		"--force-window=immediate",
		"--keep-open=yes",
		"--idle=yes",
		"--hwdec=auto-safe",
		"--network-timeout=30",
		"--input-ipc-server=" + socketPath,
		"--term-status-msg=",
		"--title=" + title,
	}
	if geometry != "" {
		args = append(args, "--geometry="+geometry)
	}
	args = append(args, url)

	cmd := exec.Command("mpv", args...)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &execProcess{cmd: cmd, ipcPath: socketPath}, nil
}

type supervisorConfig struct {
	device   ovopark.Device
	prefix   string
	geometry string
	initial  *ovopark.PlaybackInfo
}

// streamSupervisor owns one camera: fetch URL, run mpv, probe the session, and
// restart with backoff when the stream dies.
type streamSupervisor struct {
	mgr      *streamManager
	log      *console
	device   ovopark.Device
	prefix   string
	geometry string
	initial  *ovopark.PlaybackInfo

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	mu   sync.Mutex
	proc sessionProcess

	// Touched only by the run goroutine.
	probeDisabled bool
	probeRenewals int
	probeWindow   time.Time
}

func (s *streamSupervisor) logf(format string, args ...any) {
	if s.log == nil {
		return
	}
	s.log.logf(s.prefix+" "+format, args...)
}

// debugf logs extra stream details when the CLI runs with -debug.
func (s *streamSupervisor) debugf(format string, args ...any) {
	if s.mgr == nil || !s.mgr.debug || s.log == nil {
		return
	}
	s.log.logf(s.prefix+" [debug] "+format, args...)
}

func (s *streamSupervisor) setProc(proc sessionProcess) {
	s.mu.Lock()
	s.proc = proc
	s.mu.Unlock()
}

func (s *streamSupervisor) clearProc() {
	s.mu.Lock()
	s.proc = nil
	s.mu.Unlock()
}

// forceKill kills the current mpv process, if any. Used during shutdown when a
// supervisor does not finish within the grace period.
func (s *streamSupervisor) forceKill() {
	s.mu.Lock()
	proc := s.proc
	s.mu.Unlock()
	if proc != nil {
		_ = proc.Kill()
	}
}

func (s *streamSupervisor) stop() {
	s.cancel()
}

func (s *streamSupervisor) run() {
	defer close(s.done)
	defer s.mgr.unregister(s.device.DeviceID, s)

	delay := renewBaseDelay
	for {
		if s.ctx.Err() != nil {
			return
		}

		playback := s.initial
		s.initial = nil
		if playback == nil {
			s.logf("正在获取播放地址...")
			var err error
			playback, err = s.mgr.fetch(s.ctx, s.device.DeviceID)
			if err != nil {
				if s.ctx.Err() != nil {
					return
				}
				s.logf("❌ 获取播放地址失败: %v（%s 后重试）", err, delay)
				if !sleepCtx(s.ctx, jitter(delay)) {
					return
				}
				delay = nextDelay(delay)
				continue
			}
		}

		if s.ctx.Err() != nil {
			return
		}
		s.debugf("播放地址 session=%s", playback.SessionID)

		url := playback.PreferredFLVURL()
		if url == "" {
			s.logf("❌ 服务器未返回可用的播放地址（%s 后重试）", delay)
			if !sleepCtx(s.ctx, jitter(delay)) {
				return
			}
			delay = nextDelay(delay)
			continue
		}

		started := time.Now()
		err := s.playSession(playback, url)
		if s.ctx.Err() != nil {
			return
		}
		if time.Since(started) >= healthySession {
			delay = renewBaseDelay
		}

		s.logf("🔄 播放中断: %v，%s 后自动重连", err, delay)
		if !sleepCtx(s.ctx, jitter(delay)) {
			return
		}
		delay = nextDelay(delay)
	}
}

// playSession runs one mpv process. When the stream session dies, it swaps in a
// freshly authorized URL via the mpv IPC socket (loadfile) so the window stays
// open. Only when mpv itself exits (crash or user closes the window) does the
// supervisor restart the process.
func (s *streamSupervisor) playSession(playback *ovopark.PlaybackInfo, url string) error {
	proc, err := s.mgr.launch(s.geometry, s.device.DeviceName, withCacheBuster(url))
	if err != nil {
		return fmt.Errorf("启动 mpv 失败: %w", err)
	}
	s.setProc(proc)
	defer s.clearProc()

	s.logf("▶ 启动 mpv")

	waitCh := make(chan error, 1)
	go func() { waitCh <- proc.Wait() }()

	var ipc *mpvIPC
	if socketPath := proc.IPCSocket(); socketPath != "" {
		ipc = connectMPVIPC(socketPath, 2*time.Second)
		if ipc != nil {
			defer ipc.Close()
		}
	}

	if s.ctx.Err() != nil {
		terminateProcess(proc, waitCh)
		return s.ctx.Err()
	}

	probe := newProbeWatcher(s.ctx, s.mgr.renewer.client, s.probeAddr(playback), defaultProbeConfig, s.logf)
	defer probe.Stop()

	var events <-chan mpvMessage
	var progressTick <-chan time.Time
	if ipc != nil {
		events = ipc.Events()
		ticker := time.NewTicker(mpvProgressInterval)
		defer ticker.Stop()
		progressTick = ticker.C
	}

	renewDelay := renewBaseDelay
	stallTimeout := mpvStallTimeout
	sessionStarted := time.Now()
	var awaitingLoadUntil time.Time
	var posRequestID int64
	var lastPos float64
	var lastMove time.Time
	var havePos bool
	var seenProgress bool

	for {
		var trigger string
		select {
		case <-s.ctx.Done():
			terminateProcess(proc, waitCh)
			return s.ctx.Err()
		case waitErr := <-waitCh:
			if waitErr != nil {
				return fmt.Errorf("mpv 退出: %w", waitErr)
			}
			return errors.New("mpv 退出")
		case <-probe.dead:
			s.noteProbeRenewal()
			trigger = "会话已失效"
		case <-progressTick:
			if !awaitingLoadUntil.IsZero() && time.Now().Before(awaitingLoadUntil) {
				continue
			}
			if id, err := ipc.GetProperty("time-pos"); err == nil {
				posRequestID = id
			}
			continue
		case msg, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			if msg.RequestID != 0 {
				// Response to our time-pos query: watch for stalled playback.
				if msg.RequestID == posRequestID {
					posRequestID = 0
					if pos, ok := msg.Data.(float64); ok && !time.Now().Before(awaitingLoadUntil) {
						now := time.Now()
						switch {
						case !havePos:
							havePos = true
							lastPos = pos
							lastMove = now
						case pos > lastPos+0.01:
							lastPos = pos
							lastMove = now
							seenProgress = true
						case !seenProgress:
							// Give slow-to-start streams (e.g. many HEVC cams
							// decoding at once) a longer startup grace period.
							if now.Sub(sessionStarted) >= mpvStartupTimeout {
								havePos = false
								trigger = "视频流未开始"
							}
						case now.Sub(lastMove) >= stallTimeout:
							havePos = false
							trigger = "画面停滞"
						}
					}
				}
				if trigger == "" {
					continue
				}
			} else {
				if msg.Event == "file-loaded" {
					awaitingLoadUntil = time.Time{}
					continue
				}
				if msg.Event != "end-file" {
					continue
				}
				// The old file's end-file event arrives just after loadfile;
				// ignore it (and any early failure of the new file) for a short
				// grace period so one disconnect does not trigger a reload storm.
				if !awaitingLoadUntil.IsZero() {
					if time.Now().Before(awaitingLoadUntil) {
						continue
					}
					awaitingLoadUntil = time.Time{}
				}
				if msg.Reason != "eof" && msg.Reason != "error" && msg.Reason != "" {
					// "stop"/"quit"/"redirect" are emitted when we replace a
					// file ourselves; they are not stream failures.
					continue
				}
				trigger = "视频流结束"
				if msg.FileError != "" {
					trigger += "（" + msg.FileError + "）"
				}
			}
		}
		if trigger == "" {
			continue
		}
		probe.Stop()
		s.logf("⚠️ %s，正在重新连接...", trigger)

		// A session that died almost immediately is retried with backoff.
		if time.Since(sessionStarted) < healthySession {
			// Repeated stalls usually mean local decode/render pressure (e.g.
			// many 1440p HEVC streams); reload less and less often so reloads
			// do not make the load worse.
			if trigger == "画面停滞" || trigger == "视频流未开始" {
				stallTimeout *= 2
				if stallTimeout > maxStallTimeout {
					stallTimeout = maxStallTimeout
				}
			}
			if !sleepCtx(s.ctx, jitter(renewDelay)) {
				terminateProcess(proc, waitCh)
				return s.ctx.Err()
			}
			renewDelay = nextDelay(renewDelay)
		} else {
			renewDelay = renewBaseDelay
			stallTimeout = mpvStallTimeout
		}

		newPlayback, err := s.renewPlayback(s.ctx)
		if err != nil {
			terminateProcess(proc, waitCh)
			return err
		}
		newURL := newPlayback.PreferredFLVURL()
		if ipc == nil {
			// No IPC: the only way to reconnect is to restart the process.
			terminateProcess(proc, waitCh)
			return errSessionExpired
		}
		if err := ipc.LoadFile(withCacheBuster(newURL)); err != nil {
			s.logf("⚠️ 无法在原窗口重载视频流: %v", err)
			terminateProcess(proc, waitCh)
			return err
		}
		s.debugf("loadfile 已发送 session=%s", newPlayback.SessionID)
		awaitingLoadUntil = time.Now().Add(mpvReloadGrace)
		havePos = false
		seenProgress = false
		posRequestID = 0

		playback = newPlayback
		sessionStarted = time.Now()
		probe = newProbeWatcher(s.ctx, s.mgr.renewer.client, s.probeAddr(playback), defaultProbeConfig, s.logf)
		s.logf("✅ 已重新连接")
	}
}

func (s *streamSupervisor) probeAddr(playback *ovopark.PlaybackInfo) string {
	if s.probeDisabled {
		return ""
	}
	return playback.NetworkQualityQryAddr
}

// renewPlayback fetches a new playback URL, retrying with backoff while keeping
// the current mpv window open.
func (s *streamSupervisor) renewPlayback(ctx context.Context) (*ovopark.PlaybackInfo, error) {
	delay := renewBaseDelay
	for {
		playback, err := s.mgr.fetch(ctx, s.device.DeviceID)
		if err == nil && playback.PreferredFLVURL() != "" {
			s.debugf("重新获取到播放地址 session=%s", playback.SessionID)
			return playback, nil
		}
		if err == nil {
			err = errors.New("服务器未返回可用的播放地址")
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		s.logf("❌ 重新获取播放地址失败: %v（%s 后重试）", err, delay)
		if !sleepCtx(ctx, jitter(delay)) {
			return nil, ctx.Err()
		}
		delay = nextDelay(delay)
	}
}

// withCacheBuster appends a timestamp like the web player does, to avoid any
// upstream caching of the live FLV response.
func withCacheBuster(rawURL string) string {
	sep := "?"
	if strings.Contains(rawURL, "?") {
		sep = "&"
	}
	return fmt.Sprintf("%s%stmp=%d", rawURL, sep, time.Now().UnixMilli())
}

// noteProbeRenewal disables probing for this camera if it keeps reporting dead
// sessions shortly after a restart, which suggests false positives.
func (s *streamSupervisor) noteProbeRenewal() {
	now := time.Now()
	if s.probeWindow.IsZero() || now.Sub(s.probeWindow) > probeRenewWindow {
		s.probeWindow = now
		s.probeRenewals = 0
	}
	s.probeRenewals++
	if s.probeRenewals >= probeRenewLimit && !s.probeDisabled {
		s.probeDisabled = true
		s.logf("⚠️ 会话探测多次触发重连，已停用探测，改用 mpv 超时兜底")
	}
}

func terminateProcess(proc sessionProcess, waitCh <-chan error) {
	_ = proc.Signal(syscall.SIGTERM)
	select {
	case <-waitCh:
	case <-time.After(mpvTerminateGrace):
		_ = proc.Kill()
		<-waitCh
	}
}

// streamManager owns all supervisors and guarantees one mpv per camera.
type streamManager struct {
	mu      sync.Mutex
	closed  bool
	wg      sync.WaitGroup
	sups    map[int64]*streamSupervisor
	renewer *streamRenewer
	log     *console
	debug   bool

	fetch  func(context.Context, int64) (*ovopark.PlaybackInfo, error)
	launch func(geometry, title, url string) (sessionProcess, error)
}

func newStreamManager(renewer *streamRenewer, log *console, debug bool) *streamManager {
	m := &streamManager{
		sups:    make(map[int64]*streamSupervisor),
		renewer: renewer,
		log:     log,
		debug:   debug,
	}
	m.fetch = renewer.getPlaybackURL
	m.launch = func(geometry, title, url string) (sessionProcess, error) {
		return startMPV(geometry, title, url)
	}
	return m
}

func (m *streamManager) start(cfg supervisorConfig) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	old := m.sups[cfg.device.DeviceID]
	m.mu.Unlock()

	if old != nil {
		old.stop()
		if !waitDone(old.done, shutdownGrace) {
			old.forceKill()
			waitDone(old.done, time.Second)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	s := &streamSupervisor{
		mgr:      m,
		log:      m.log,
		device:   cfg.device,
		prefix:   cfg.prefix,
		geometry: cfg.geometry,
		initial:  cfg.initial,
		ctx:      ctx,
		cancel:   cancel,
		done:     make(chan struct{}),
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		cancel()
		return
	}
	m.sups[cfg.device.DeviceID] = s
	m.wg.Add(1)
	m.mu.Unlock()

	go func() {
		defer m.wg.Done()
		s.run()
	}()
}

func (m *streamManager) unregister(deviceID int64, s *streamSupervisor) {
	m.mu.Lock()
	if m.sups[deviceID] == s {
		delete(m.sups, deviceID)
	}
	m.mu.Unlock()
}

// stopAll stops every supervisor and waits up to shutdownGrace for them to
// finish, killing any remaining mpv afterwards.
func (m *streamManager) stopAll() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	sups := make([]*streamSupervisor, 0, len(m.sups))
	for _, s := range m.sups {
		sups = append(sups, s)
	}
	m.mu.Unlock()

	for _, s := range sups {
		s.stop()
	}

	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return
	case <-time.After(shutdownGrace):
	}

	for _, s := range sups {
		s.forceKill()
	}
	select {
	case <-done:
	case <-time.After(time.Second):
	}
}

func waitDone(done <-chan struct{}, timeout time.Duration) bool {
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func nextDelay(d time.Duration) time.Duration {
	d *= 2
	if d > renewMaxDelay {
		d = renewMaxDelay
	}
	return d
}

// jitter adds up to +/-25% noise to avoid synchronized reconnects.
func jitter(d time.Duration) time.Duration {
	factor := 0.75 + rand.Float64()*0.5
	return time.Duration(float64(d) * factor)
}
