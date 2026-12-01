package ovopark

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func newTestServer(handler http.HandlerFunc) (*httptest.Server, *Client) {
	ts := httptest.NewServer(handler)
	c, err := NewClient()
	if err != nil {
		panic(err)
	}
	c.SetTicket("test-ticket")
	c.SetDeviceSerialNo("test-device-serial")
	c.bossBaseURL = ts.URL
	c.wwwBaseURL = ts.URL
	return ts, c
}

func wrapResponse(t *testing.T, data any) []byte {
	t.Helper()
	resp := APIResponse{
		Code:    "0",
		Message: "SUCCESS",
		Data:    data,
	}
	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestListStores(t *testing.T) {
	stores := []Store{
		{ID: 625055, Name: "北角丹拿道店", Address: "丹拿道", Longitude: 114.206828, Latitude: 22.287809,
			CountryCode: "CHN_HK", Location: "810003", VideoCount: 1, GroupID: 24918,
			OrganizeID: 768413, OrganizeName: "香港特别行政区"},
		{ID: 625056, Name: "彩華花園店", Address: "彩華花園", Longitude: 114.21, Latitude: 22.29,
			CountryCode: "CHN_HK", VideoCount: 6, GroupID: 24918},
	}

	ts, c := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if r.Header.Get("ovo-authorization") == "" {
			t.Error("missing ovo-authorization header")
		}
		w.Write(wrapResponse(t, storeListResponse{Total: 2, Rows: stores}))
	})
	defer ts.Close()

	result, total, err := c.ListStores(24918, 1, 20)
	if err != nil {
		t.Fatalf("ListStores failed: %v", err)
	}
	if total != 2 {
		t.Errorf("expected total 2, got %d", total)
	}
	if len(result) != 2 {
		t.Errorf("expected 2 stores, got %d", len(result))
	}
	if result[0].Name != "北角丹拿道店" {
		t.Errorf("unexpected store name: %s", result[0].Name)
	}
}

func TestListDevices(t *testing.T) {
	devices := []Device{
		{DeviceID: 5659155, DeviceName: "北角五洲大厦店04", Online: 1, DeptID: 568486,
			ThumbURL: "https://example.com/thumb.jpg", CanPtzFlag: 0, AccessType: 2},
		{DeviceID: 5659156, DeviceName: "北角五洲大厦店05", Online: 1, DeptID: 568486},
	}

	ts, c := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("expected GET, got %s", r.Method)
		}
		if r.URL.Query().Get("deptId") != "568486" {
			t.Errorf("expected deptId=568486, got %s", r.URL.Query().Get("deptId"))
		}
		w.Write(wrapResponse(t, devices))
	})
	defer ts.Close()

	result, err := c.ListDevices(568486)
	if err != nil {
		t.Fatalf("ListDevices failed: %v", err)
	}
	if len(result) != 2 {
		t.Errorf("expected 2 devices, got %d", len(result))
	}
	if result[0].DeviceName != "北角五洲大厦店04" {
		t.Errorf("unexpected device name: %s", result[0].DeviceName)
	}
}

func TestGetPlaybackURL(t *testing.T) {
	playback := PlaybackInfo{
		DeviceID:      5659155,
		FLV:           "http://ds-hs-johor-g1-001.ovopark.com:5581/rtsp/test.flv",
		TLSFLV:        "https://ds-hs-johor-g1-001-esa.ovopark.com:5582/rtsp/test.flv",
		HLS:           "http://45.78.208.143:4088/live/test/index.m3u8",
		TLSHLS:        "https://ds-hs-johor-g1-001.ovopark.com:4089/live/test/index.m3u8",
		RTMP:          "rtmp://45.78.208.143:2935/rtsp/test",
		RTSP:          "rtsp://ds-hs-johor-g1-001.ovopark.com:5555/rtsp/test",
		SessionID:     "test-session-id",
		VEncodingName: "H265",
		NewMediaType:  true,
	}

	ts, c := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("expected POST, got %s", r.Method)
		}
		var req startNewMediaPlayRequest
		json.NewDecoder(r.Body).Decode(&req)
		if req.DeviceID != 5659155 {
			t.Errorf("expected deviceId 5659155, got %d", req.DeviceID)
		}
		if req.IsSlave != 0 {
			t.Errorf("expected isSlave 0, got %d", req.IsSlave)
		}
		if req.RealPlayType != 1 {
			t.Errorf("expected realPlayType 1, got %d", req.RealPlayType)
		}
		if req.PlayCloudMediaFlag != 0 {
			t.Errorf("expected playCloudMediaFlag 0, got %d", req.PlayCloudMediaFlag)
		}
		if req.Permanent != nil {
			t.Errorf("expected permanent to be omitted, got %v", *req.Permanent)
		}
		if req.Timeout != nil {
			t.Errorf("expected timeout to be omitted, got %v", *req.Timeout)
		}
		w.Write(wrapResponse(t, playback))
	})
	defer ts.Close()

	result, err := c.GetPlaybackURL(5659155)
	if err != nil {
		t.Fatalf("GetPlaybackURL failed: %v", err)
	}
	if result.DeviceID != 5659155 {
		t.Errorf("expected deviceId 5659155, got %d", result.DeviceID)
	}
	if result.TLSFLV == "" {
		t.Error("TLSFLV should not be empty")
	}
	if result.SessionID != "test-session-id" {
		t.Errorf("unexpected sessionId: %s", result.SessionID)
	}
}

func TestAPIError(t *testing.T) {
	ts, c := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		resp := APIResponse{
			Code:    "10001",
			Message: "device offline",
		}
		json.NewEncoder(w).Encode(resp)
	})
	defer ts.Close()

	_, err := c.GetPlaybackURL(999999)
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	apiErr, ok := err.(*APIError)
	if !ok {
		t.Errorf("expected *APIError, got %T", err)
	}
	if apiErr.Code != "10001" {
		t.Errorf("expected code 10001, got %s", apiErr.Code)
	}
}

func TestParseCostInfo(t *testing.T) {
	raw := `{"canPlay":true,"authType":"FULL","allowDuration":-1,"firstModule":"SHOP_INSPECTION","isExpired":false,"deptId":568486}`
	ci, err := ParseCostInfo(raw)
	if err != nil {
		t.Fatalf("ParseCostInfo failed: %v", err)
	}
	if !ci.CanPlay {
		t.Error("expected CanPlay=true")
	}
	if ci.AuthType != "FULL" {
		t.Errorf("expected FULL, got %s", ci.AuthType)
	}
	if ci.DeptID != 568486 {
		t.Errorf("expected deptId 568486, got %d", ci.DeptID)
	}
}

func TestAuthHeader(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.SetTicket("abc123")
	c.SetDeviceSerialNo("def456")
	c.SetLanguage("SIMPLIFIED_CHINESE")
	c.SetTimezone("GMT+8:00")

	osName := runtime.GOOS
	switch osName {
	case "darwin":
		osName = "MacOS"
	case "linux":
		osName = "Linux"
	case "windows":
		osName = "Windows"
	}

	header := c.authHeader()
	expected := "abc123 " + osName + " 1.0 SIMPLIFIED_CHINESE GMT+8:00 Chrome%E6%B5%8F%E8%A7%88%E5%99%A8 def456"
	if header != expected {
		t.Errorf("unexpected auth header:\n  got: %s\n  want: %s", header, expected)
	}
}

func TestGetPlaybackURLWithOptions(t *testing.T) {
	var raw map[string]json.RawMessage

	ts, c := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		if err := json.Unmarshal(body, &raw); err != nil {
			t.Errorf("unmarshal body: %v", err)
		}
		w.Write(wrapResponse(t, PlaybackInfo{DeviceID: 5659155, TLSFLV: "https://example.com/live.flv"}))
	})
	defer ts.Close()

	_, err := c.GetPlaybackURLWithOptions(5659155, PlaybackOptions{
		Permanent: true,
		Timeout:   1700000000,
	})
	if err != nil {
		t.Fatalf("GetPlaybackURLWithOptions failed: %v", err)
	}

	if got := string(raw["permanent"]); got != "true" {
		t.Errorf("expected permanent=true, got %s", got)
	}
	if got := string(raw["timeout"]); got != "1700000000" {
		t.Errorf("expected timeout=1700000000, got %s", got)
	}
}

func TestPreferredFLVURL(t *testing.T) {
	cases := []struct {
		name     string
		playback PlaybackInfo
		want     string
	}{
		{"tls preferred", PlaybackInfo{TLSFLV: "https://tls.flv", FLV: "http://plain.flv"}, "https://tls.flv"},
		{"flv fallback", PlaybackInfo{FLV: "http://plain.flv"}, "http://plain.flv"},
		{"none", PlaybackInfo{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.playback.PreferredFLVURL(); got != tc.want {
				t.Errorf("PreferredFLVURL() = %q, want %q", got, tc.want)
			}
		})
	}

	var nilPlayback *PlaybackInfo
	if got := nilPlayback.PreferredFLVURL(); got != "" {
		t.Errorf("nil PreferredFLVURL() = %q, want empty", got)
	}
}

func TestRefreshTokenConcurrentWithAuthHeader(t *testing.T) {
	ts, c := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "reFreshToken") {
			w.Write(wrapResponse(t, map[string]string{"token": "new-ticket"}))
			return
		}
		w.Write(wrapResponse(t, UserInfo{ID: 1, UserName: "tester"}))
	})
	defer ts.Close()

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if err := c.RefreshToken(); err != nil {
				t.Errorf("RefreshToken: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			if header := c.authHeader(); header == "" {
				t.Error("authHeader returned empty")
			}
		}()
	}
	wg.Wait()

	if c.authHeader() == "" {
		t.Error("auth header empty after refresh")
	}
}

func TestGetStoreTree(t *testing.T) {
	nodes := []TreeNode{
		{ID: "S_625055", PID: "24918", Text: "北角丹拿道店", DeviceCount: 10,
			Attributes: TreeNodeAttrs{Level: 5, Latitude: 22.287809, Longitude: 114.206828, TimeZone: 8}},
	}

	ts, c := newTestServer(func(w http.ResponseWriter, r *http.Request) {
		w.Write(wrapResponse(t, nodes))
	})
	defer ts.Close()

	result, err := c.GetStoreTree(24918, "")
	if err != nil {
		t.Fatalf("GetStoreTree failed: %v", err)
	}
	if len(result) != 1 {
		t.Errorf("expected 1 node, got %d", len(result))
	}
	if result[0].ID != "S_625055" {
		t.Errorf("unexpected node id: %s", result[0].ID)
	}
}
