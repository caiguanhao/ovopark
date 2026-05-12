package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/caiguanhao/ovopark"
)

type streamSession struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
}

var (
	streamSessions   []streamSession
	streamSessionsMu sync.Mutex
)

func trackStream(cmd *exec.Cmd, cancel context.CancelFunc) {
	streamSessionsMu.Lock()
	streamSessions = append(streamSessions, streamSession{cmd: cmd, cancel: cancel})
	streamSessionsMu.Unlock()
	go func() {
		cmd.Wait()
	}()
}

func killAllStreams() {
	streamSessionsMu.Lock()
	defer streamSessionsMu.Unlock()
	for _, s := range streamSessions {
		s.cancel()
		s.cmd.Process.Signal(syscall.SIGTERM)
	}
}

func main() {
	defer killAllStreams()

	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
		<-ch
		killAllStreams()
		os.Exit(0)
	}()

	debug := flag.Bool("debug", false, "打印所有 HTTP 请求和响应")
	tokenFile := flag.String("token-file", "ovopark.token.json", "token 保存路径")
	flag.Parse()

	client, err := ovopark.NewClient()
	if err != nil {
		fmt.Fprintf(os.Stderr, "create client: %v\n", err)
		os.Exit(1)
	}
	client.SetDebug(*debug)

	fmt.Println("=== 万店掌 (OvoPark) 客户端 ===")
	if *debug {
		fmt.Println("[DEBUG 模式已开启]")
	}

	// Try to load existing token
	var info *ovopark.UserInfo
	if td, err := client.LoadToken(*tokenFile); err == nil {
		fmt.Printf("加载已保存的 token (用户: %s)...\n", td.UserName)
		if info, err = client.GetMyInfo(); err == nil {
			fmt.Printf("✅ token 有效! 用户: %s (ID: %d, 企业ID: %d)\n\n", info.UserName, info.ID, info.EnterpriseID)
		} else {
			fmt.Printf("⚠️ token 已失效: %v\n", err)
			fmt.Println("正在尝试刷新 token...")
			if refreshErr := client.RefreshToken(); refreshErr == nil {
				if info, err = client.GetMyInfo(); err == nil {
					fmt.Printf("✅ token 刷新成功! 用户: %s (ID: %d, 企业ID: %d)\n\n", info.UserName, info.ID, info.EnterpriseID)
					if saveErr := client.SaveToken(*tokenFile, info); saveErr != nil {
						fmt.Printf("⚠️ 保存刷新后的 token 失败: %v\n", saveErr)
					} else {
						fmt.Printf("📁 刷新后的 token 已保存至 %s\n\n", *tokenFile)
					}
				} else {
					fmt.Printf("⚠️ 刷新后仍无法验证: %v\n", err)
					info = nil
				}
			} else {
				fmt.Printf("⚠️ token 刷新失败: %v\n", refreshErr)
				info = nil
			}
			fmt.Println()
		}
	}
	fmt.Println()

	// Step 1: Login if needed
	if info == nil {
		info = login(client)
		if info == nil {
			return
		}
		if err := client.SaveToken(*tokenFile, info); err != nil {
			fmt.Printf("⚠️ 保存 token 失败: %v\n", err)
		} else {
			fmt.Printf("📁 token 已保存至 %s\n\n", *tokenFile)
		}
	}

	// Main loop
	for {
		store, back := selectStore(client, info.EnterpriseID)
		if back {
			fmt.Println("再见!")
			return
		}
		if store == nil {
			continue
		}

		for {
			devices, back := selectDevices(client, store.ID)
			if back {
				break
			}
			if len(devices) == 0 {
				continue
			}

			openDevices(client, devices)
			break
		}
	}
}

func login(client *ovopark.Client) *ovopark.UserInfo {
	reader := bufio.NewReader(os.Stdin)

	fmt.Print("手机号: ")
	username, _ := reader.ReadString('\n')
	username = strings.TrimSpace(username)

	fmt.Print("密码: ")
	password, _ := reader.ReadString('\n')
	password = strings.TrimSpace(password)

	if username == "" || password == "" {
		fmt.Println("用户名和密码不能为空。")
		return nil
	}

	fmt.Println("正在初始化会话...")
	if err := client.InitSession(); err != nil {
		fmt.Printf("❌ 初始化会话失败: %v\n", err)
		return nil
	}

	fmt.Println("正在登录...")
	info, err := client.Login(ovopark.LoginRequest{
		UserName:       username,
		Password:       ovopark.HashPassword(password),
		LoginType:      1,
		DeviceSerialNo: client.DeviceSerialNo(),
		DeviceName:     "Chrome浏览器",
		NationalCode:   "86",
	})
	if err != nil {
		fmt.Printf("❌ 登录失败: %v\n", err)
		return nil
	}

	fmt.Printf("✅ 登录成功! 用户: %s (ID: %d, 企业ID: %d)\n\n", info.UserName, info.ID, info.EnterpriseID)
	return info
}

func selectStore(client *ovopark.Client, enterpriseID int64) (*ovopark.Store, bool) {
	fmt.Println("正在加载门店列表...")
	stores, total, err := client.ListStores(enterpriseID, 1, 200)
	if err != nil {
		fmt.Printf("❌ 加载门店列表失败: %v\n", err)
		return nil, true
	}

	if len(stores) == 0 {
		fmt.Println("没有找到门店。")
		return nil, true
	}

	fmt.Printf("共 %d 个门店:\n\n", total)
	for i, s := range stores {
		loc := s.Location
		if s.OrganizeName != "" {
			loc = s.OrganizeName
		}
		fmt.Printf("  %3d. %s (%s) - %d个摄像头\n", i+1, s.Name, loc, s.DevCount)
	}
	fmt.Println("   0. 退出")

	fmt.Println()
	fmt.Print("请选择门店 (输入序号): ")
	var choice string
	fmt.Scanln(&choice)

	if choice == "0" || choice == "" {
		return nil, true
	}

	idx, err := strconv.Atoi(choice)
	if err != nil || idx < 1 || idx > len(stores) {
		fmt.Println("无效的选择，请重试。")
		return nil, false
	}

	return &stores[idx-1], false
}

func selectDevices(client *ovopark.Client, storeID int64) ([]ovopark.Device, bool) {
	fmt.Printf("正在加载摄像头列表...\n")
	devices, err := client.ListDevices(storeID)
	if err != nil {
		fmt.Printf("❌ 加载摄像头失败: %v\n", err)
		return nil, true
	}

	if len(devices) == 0 {
		fmt.Println("该门店没有摄像头。")
		return nil, true
	}

	fmt.Printf("共 %d 个摄像头:\n\n", len(devices))
	for i, d := range devices {
		status := "离线"
		if d.Online == 1 {
			status = "在线"
		}
		fmt.Printf("  %3d. %s [%s]\n", i+1, d.DeviceName, status)
	}
	fmt.Println("   0. 返回")
	fmt.Println("   直接回车 = 全部打开")

	fmt.Println()
	fmt.Print("请选择摄像头 (输入序号，多个用逗号分隔): ")
	input, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	input = strings.TrimSpace(input)

	if input == "0" {
		return nil, true
	}

	// Empty input → select all
	if input == "" {
		return devices, false
	}

	// Parse comma/space separated numbers
	var selected []ovopark.Device
	parts := strings.FieldsFunc(input, func(r rune) bool {
		return r == ',' || r == ' ' || r == ';'
	})
	for _, p := range parts {
		idx, err := strconv.Atoi(p)
		if err != nil || idx < 1 || idx > len(devices) {
			continue
		}
		selected = append(selected, devices[idx-1])
	}

	if len(selected) == 0 {
		fmt.Println("没有有效选择，请重试。")
		return nil, false
	}

	return selected, false
}

func openDevices(client *ovopark.Client, devices []ovopark.Device) {
	n := len(devices)
	rows, cols := arrange(n)

	if n > 1 {
		fmt.Printf("\n平铺: %d行 x %d列\n", rows, cols)
		if !confirm("将打开 %d 个摄像头，确认?", n) {
			return
		}
		fmt.Println()
	}

	batch := n > 1

	if batch {
		openBatch(client, devices, cols)
	} else {
		d := devices[0]
		fmt.Printf("\n%s\n", d.DeviceName)
		playback, err := client.GetPlaybackURL(d.DeviceID)
		if err != nil {
			fmt.Printf("  ❌ 获取失败: %v\n", err)
			return
		}
		printPlayback(playback)

		url := playback.TLSFLV
		if url == "" {
			url = playback.FLV
		}
		if url == "" {
			fmt.Println("  ❌ 没有可用的播放地址")
			return
		}

		if !confirm("用 mpv 打开?") {
			return
		}

		cmd := runMPV("", d.DeviceName, url)
		if cmd != nil {
			ctx, cancel := context.WithCancel(context.Background())
			trackStream(cmd, cancel)
			if playback.NetworkQualityQryAddr != "" {
				startKeepAlive(ctx, playback.NetworkQualityQryAddr)
			}
		}
	}
}

func openBatch(client *ovopark.Client, devices []ovopark.Device, cols int) {
	n := len(devices)
	conc := runtime.NumCPU()
	sem := make(chan struct{}, conc)

	type result struct {
		idx      int
		name     string
		url      string
		addr     string
		geometry string
		err      error
	}
	results := make([]result, n)
	var wg sync.WaitGroup

	for i, d := range devices {
		wg.Add(1)
		go func(i int, d ovopark.Device) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			r := result{idx: i, name: d.DeviceName}
			r.geometry = mpvGeometry(i, cols, n)

			fmt.Printf("[%d/%d] 正在获取 %s 的直播地址...\n", i+1, n, d.DeviceName)
			playback, err := client.GetPlaybackURL(d.DeviceID)
			if err != nil {
				r.err = err
				results[i] = r
				return
			}
			url := playback.TLSFLV
			if url == "" {
				url = playback.FLV
			}
			r.url = url
			r.addr = playback.NetworkQualityQryAddr
			results[i] = r
		}(i, d)
	}
	wg.Wait()

	for _, r := range results {
		if r.err != nil {
			fmt.Printf("[%d/%d] %s ❌ %v\n", r.idx+1, n, r.name, r.err)
		} else if r.url == "" {
			fmt.Printf("[%d/%d] %s ❌ 没有可用的播放地址\n", r.idx+1, n, r.name)
		} else {
			fmt.Printf("[%d/%d] %s ✓\n", r.idx+1, n, r.name)
			cmd := runMPV(r.geometry, r.name, r.url)
			if cmd != nil {
				ctx, cancel := context.WithCancel(context.Background())
				trackStream(cmd, cancel)
				if r.addr != "" {
					startKeepAlive(ctx, r.addr)
				}
			}
		}
	}
}

func runMPV(geometry, title, url string) *exec.Cmd {
	fmt.Printf("  启动 mpv: %s\n", title)
	args := []string{
		"--mute=yes",
		"--force-window=immediate",
		"--title=" + title,
		url,
	}
	if geometry != "" {
		args = append(args, "--geometry="+geometry)
	}
	cmd := exec.Command("mpv", args...)
	if err := cmd.Start(); err != nil {
		fmt.Printf("  ❌ 启动 mpv 失败: %v\n", err)
		return nil
	}
	return cmd
}

func startKeepAlive(ctx context.Context, addr string) {
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if addr == "" {
					return
				}
				resp, err := http.Get(addr)
				if err != nil {
					continue
				}
				resp.Body.Close()
			}
		}
	}()
}

func confirm(prompt string, args ...any) bool {
	fmt.Printf(prompt+" (Y/n): ", args...)
	var choice string
	fmt.Scanln(&choice)
	choice = strings.TrimSpace(strings.ToLower(choice))
	return choice == "" || choice == "y" || choice == "yes"
}

func arrange(size int) (rows, cols int) {
	x := math.Sqrt(float64(size))
	rows = int(math.Round(x))
	cols = int(math.Ceil(float64(size) / math.Round(x)))
	return
}

func mpvGeometry(nth, cols, size int) string {
	if size <= 1 {
		return ""
	}
	rows := int(math.Ceil(float64(size) / float64(cols)))
	cp := 0
	if cols > 1 {
		cp = int(math.Floor(100 / float64(cols-1)))
	}
	rp := 0
	if rows > 1 {
		rp = int(math.Floor(100 / float64(rows-1)))
	}
	w := int(math.Floor(100 / float64(cols)))
	x := nth % cols * cp
	y := nth / cols * rp
	return fmt.Sprintf("%d%%+%d%%+%d%%", w, x, y)
}

func printPlayback(p *ovopark.PlaybackInfo) {
	if p.TLSFLV != "" {
		fmt.Printf("  FLV (HTTPS):  %s\n", p.TLSFLV)
	}
	if p.TLSHLS != "" {
		fmt.Printf("  HLS (HTTPS):  %s\n", p.TLSHLS)
	}
	if p.FLV != "" {
		fmt.Printf("  FLV (HTTP):   %s\n", p.FLV)
	}
	if p.RTSP != "" {
		fmt.Printf("  RTSP:         %s\n", p.RTSP)
	}
	if p.RTMP != "" {
		fmt.Printf("  RTMP:         %s\n", p.RTMP)
	}
	fmt.Printf("  编码:          %s\n", p.VEncodingName)
	fmt.Printf("  设备型号:      %s\n", p.MainDeviceType)
	fmt.Printf("  会话ID:        %s\n", p.SessionID)
}
