package main

import (
	"context"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/caiguanhao/ovopark"
)

func main() {
	console := newConsole()

	debug := flag.Bool("debug", false, "打印所有 HTTP 请求和响应")
	tokenFile := flag.String("token-file", "ovopark.token.json", "token 保存路径")
	longPush := flag.Bool("long-push", false, "实验性：请求服务端长推（permanent/timeout），可能延长播放会话")
	flag.Parse()

	if _, err := exec.LookPath("mpv"); err != nil {
		console.printf("❌ 未找到 mpv，请先安装（macOS: brew install mpv）\n")
		return
	}

	client, err := ovopark.NewClient()
	if err != nil {
		fmt.Fprintf(os.Stderr, "create client: %v\n", err)
		os.Exit(1)
	}
	client.SetDebug(*debug)

	console.printf("=== 万店掌 (OvoPark) 客户端 ===\n")
	if *debug {
		console.printf("[DEBUG 模式已开启]\n")
	}

	// Try to load existing token
	var info *ovopark.UserInfo
	if td, err := client.LoadToken(*tokenFile); err == nil {
		console.printf("加载已保存的 token (用户: %s)...\n", td.UserName)
		if info, err = client.GetMyInfo(); err == nil {
			console.printf("✅ token 有效! 用户: %s (ID: %d, 企业ID: %d)\n\n", info.UserName, info.ID, info.EnterpriseID)
		} else {
			console.printf("⚠️ token 已失效: %v\n", err)
			console.printf("正在尝试刷新 token...\n")
			if refreshErr := client.RefreshToken(); refreshErr == nil {
				if info, err = client.GetMyInfo(); err == nil {
					console.printf("✅ token 刷新成功! 用户: %s (ID: %d, 企业ID: %d)\n\n", info.UserName, info.ID, info.EnterpriseID)
					if saveErr := client.SaveToken(*tokenFile, info); saveErr != nil {
						console.printf("⚠️ 保存刷新后的 token 失败: %v\n", saveErr)
					} else {
						console.printf("📁 刷新后的 token 已保存至 %s\n\n", *tokenFile)
					}
				} else {
					console.printf("⚠️ 刷新后仍无法验证: %v\n", err)
					info = nil
				}
			} else {
				console.printf("⚠️ token 刷新失败: %v\n", refreshErr)
				info = nil
			}
			console.printf("\n")
		}
	}
	console.printf("\n")

	// Step 1: Login if needed
	if info == nil {
		info = login(console, client)
		if info == nil {
			return
		}
		if err := client.SaveToken(*tokenFile, info); err != nil {
			console.printf("⚠️ 保存 token 失败: %v\n", err)
		} else {
			console.printf("📁 token 已保存至 %s\n\n", *tokenFile)
		}
	}

	refresher := newTokenRefresher(client, *tokenFile, info, console)
	renewer := newStreamRenewer(client, refresher, console, *longPush, min(runtime.NumCPU(), 4))
	manager := newStreamManager(renewer, console, *debug)
	defer manager.stopAll()

	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
		<-ch
		console.printf("\n正在停止所有视频流...\n")
		manager.stopAll()
		os.Exit(0)
	}()

	// Main loop
	for {
		store, back := selectStore(console, client, info.EnterpriseID)
		if back {
			console.printf("再见!\n")
			return
		}
		if store == nil {
			continue
		}

		for {
			devices, back := selectDevices(console, client, store.ID)
			if back {
				break
			}
			if len(devices) == 0 {
				continue
			}

			openDevices(console, manager, devices)
			break
		}
	}
}

func login(c *console, client *ovopark.Client) *ovopark.UserInfo {
	username, ok := c.ask("手机号: ")
	if !ok {
		return nil
	}
	password, ok := c.ask("密码: ")
	if !ok {
		return nil
	}

	if username == "" || password == "" {
		c.printf("用户名和密码不能为空。\n")
		return nil
	}

	c.printf("正在初始化会话...\n")
	if err := client.InitSession(); err != nil {
		c.printf("❌ 初始化会话失败: %v\n", err)
		return nil
	}

	c.printf("正在登录...\n")
	info, err := client.Login(ovopark.LoginRequest{
		UserName:       username,
		Password:       ovopark.HashPassword(password),
		LoginType:      1,
		DeviceSerialNo: client.DeviceSerialNo(),
		DeviceName:     "Chrome浏览器",
		NationalCode:   "86",
	})
	if err != nil {
		c.printf("❌ 登录失败: %v\n", err)
		return nil
	}

	c.printf("✅ 登录成功! 用户: %s (ID: %d, 企业ID: %d)\n\n", info.UserName, info.ID, info.EnterpriseID)
	return info
}

func selectStore(c *console, client *ovopark.Client, enterpriseID int64) (*ovopark.Store, bool) {
	c.printf("正在加载门店列表...\n")
	stores, total, err := client.ListStores(enterpriseID, 1, 200)
	if err != nil {
		c.printf("❌ 加载门店列表失败: %v\n", err)
		return nil, true
	}

	if len(stores) == 0 {
		c.printf("没有找到门店。\n")
		return nil, true
	}

	c.printf("共 %d 个门店:\n\n", total)
	for i, s := range stores {
		loc := s.Location
		if s.OrganizeName != "" {
			loc = s.OrganizeName
		}
		c.printf("  %3d. %s (%s) - %d个摄像头\n", i+1, s.Name, loc, s.DevCount)
	}
	c.printf("   0. 退出\n")

	c.printf("\n")
	choice, ok := c.ask("请选择门店 (输入序号): ")
	if !ok || choice == "0" || choice == "" {
		return nil, true
	}

	idx, err := strconv.Atoi(choice)
	if err != nil || idx < 1 || idx > len(stores) {
		c.printf("无效的选择，请重试。\n")
		return nil, false
	}

	return &stores[idx-1], false
}

func selectDevices(c *console, client *ovopark.Client, storeID int64) ([]ovopark.Device, bool) {
	c.printf("正在加载摄像头列表...\n")
	devices, err := client.ListDevices(storeID)
	if err != nil {
		c.printf("❌ 加载摄像头失败: %v\n", err)
		return nil, true
	}

	if len(devices) == 0 {
		c.printf("该门店没有摄像头。\n")
		return nil, true
	}

	c.printf("共 %d 个摄像头:\n\n", len(devices))
	for i, d := range devices {
		status := "离线"
		if d.Online == 1 {
			status = "在线"
		}
		c.printf("  %3d. %s [%s]\n", i+1, d.DeviceName, status)
	}
	c.printf("   0. 返回\n")
	c.printf("   直接回车 = 全部打开\n")

	c.printf("\n")
	input, ok := c.ask("请选择摄像头 (输入序号，多个用逗号分隔): ")
	if !ok || input == "0" {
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
		c.printf("没有有效选择，请重试。\n")
		return nil, false
	}

	return selected, false
}

func openDevices(c *console, manager *streamManager, devices []ovopark.Device) {
	n := len(devices)
	rows, cols := arrange(n)

	if n > 1 {
		c.printf("\n平铺: %d行 x %d列\n", rows, cols)
		if !c.confirm("将打开 %d 个摄像头，确认?", n) {
			return
		}
		c.printf("\n")
	}

	batch := n > 1

	if batch {
		openBatch(c, manager, devices, cols)
	} else {
		d := devices[0]
		c.printf("\n%s\n", d.DeviceName)
		playback, err := manager.renewer.getPlaybackURL(context.Background(), d.DeviceID)
		if err != nil {
			c.printf("  ❌ 获取失败: %v\n", err)
			return
		}
		printPlayback(c, playback)

		if playback.PreferredFLVURL() == "" {
			c.printf("  ❌ 没有可用的播放地址\n")
			return
		}

		if !c.confirm("用 mpv 打开?") {
			return
		}

		manager.start(supervisorConfig{
			device:  d,
			prefix:  "[" + d.DeviceName + "]",
			initial: playback,
		})
	}
}

func openBatch(c *console, manager *streamManager, devices []ovopark.Device, cols int) {
	n := len(devices)

	type result struct {
		idx      int
		device   ovopark.Device
		playback *ovopark.PlaybackInfo
		geometry string
		err      error
	}
	results := make([]result, n)
	var wg sync.WaitGroup

	for i, d := range devices {
		wg.Add(1)
		go func(i int, d ovopark.Device) {
			defer wg.Done()

			r := result{idx: i, device: d}
			r.geometry = mpvGeometry(i, cols, n)

			c.printf("[%d/%d] 正在获取 %s 的直播地址...\n", i+1, n, d.DeviceName)
			playback, err := manager.renewer.getPlaybackURL(context.Background(), d.DeviceID)
			r.playback = playback
			r.err = err
			results[i] = r
		}(i, d)
	}
	wg.Wait()

	for _, r := range results {
		name := r.device.DeviceName
		if r.err != nil {
			c.printf("[%d/%d] %s ❌ %v\n", r.idx+1, n, name, r.err)
		} else if r.playback.PreferredFLVURL() == "" {
			c.printf("[%d/%d] %s ❌ 没有可用的播放地址\n", r.idx+1, n, name)
		} else {
			c.printf("[%d/%d] %s ✓\n", r.idx+1, n, name)
			manager.start(supervisorConfig{
				device:   r.device,
				prefix:   fmt.Sprintf("[%d/%d] %s", r.idx+1, n, name),
				geometry: r.geometry,
				initial:  r.playback,
			})
		}
	}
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

func printPlayback(c *console, p *ovopark.PlaybackInfo) {
	if p.TLSFLV != "" {
		c.printf("  FLV (HTTPS):  %s\n", p.TLSFLV)
	}
	if p.TLSHLS != "" {
		c.printf("  HLS (HTTPS):  %s\n", p.TLSHLS)
	}
	if p.FLV != "" {
		c.printf("  FLV (HTTP):   %s\n", p.FLV)
	}
	if p.RTSP != "" {
		c.printf("  RTSP:         %s\n", p.RTSP)
	}
	if p.RTMP != "" {
		c.printf("  RTMP:         %s\n", p.RTMP)
	}
	c.printf("  编码:          %s\n", p.VEncodingName)
	c.printf("  设备型号:      %s\n", p.MainDeviceType)
	c.printf("  会话ID:        %s\n", p.SessionID)
}
