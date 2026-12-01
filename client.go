package ovopark

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	BossAPIBase = "https://boss.ovopark.com"
	WWWAPIBase  = "https://www.ovopark.com"

	eagleEyeAppName = "ix047@6a33a7997ac789c"
	appVersion      = "1.0"
	defaultLanguage = "SIMPLIFIED_CHINESE"
	defaultTimezone = "GMT+8:00"
)

func genEagleEyeIDs() (sessionID, traceID string, err error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("generate eagleeye IDs: %w", err)
	}
	h := hex.EncodeToString(b)
	return h[:24], h, nil
}

// Client is the OvoPark API client.
// Authentication state is safe for concurrent use, so playback supervisors can
// refresh the ticket while other goroutines make API calls.
type Client struct {
	httpClient     *http.Client
	bossBaseURL    string
	wwwBaseURL     string
	wwwParsedURL   *url.URL
	ticket         string
	deviceSerialNo string
	language       string
	timezone       string
	goos           string
	browserEncoded string
	debug          bool
	debugWriter    io.Writer

	authMu    sync.RWMutex // guards ticket, deviceSerialNo, language, timezone
	refreshMu sync.Mutex   // serializes RefreshToken calls
}

// NewClient creates a new Client with default settings.
func NewClient() (*Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("create cookie jar: %w", err)
	}

	wwwURL, err := url.Parse(WWWAPIBase)
	if err != nil {
		return nil, fmt.Errorf("parse www base URL: %w", err)
	}

	osName := runtime.GOOS
	switch osName {
	case "darwin":
		osName = "MacOS"
	case "linux":
		osName = "Linux"
	case "windows":
		osName = "Windows"
	}

	return &Client{
		httpClient:     &http.Client{Timeout: 30 * time.Second, Jar: jar},
		bossBaseURL:    BossAPIBase,
		wwwBaseURL:     WWWAPIBase,
		wwwParsedURL:   wwwURL,
		language:       defaultLanguage,
		timezone:       defaultTimezone,
		goos:           osName,
		browserEncoded: url.QueryEscape("Chrome浏览器"),
	}, nil
}

// SetHTTPClient overrides the default HTTP client.
func (c *Client) SetHTTPClient(hc *http.Client) {
	c.httpClient = hc
}

// SetTicket sets the authentication ticket (ovo_ticket).
func (c *Client) SetTicket(ticket string) {
	c.authMu.Lock()
	c.ticket = ticket
	c.authMu.Unlock()
}

// SetDeviceSerialNo sets the device serial number (ovo_deviceSerialNo).
func (c *Client) SetDeviceSerialNo(serialNo string) {
	c.authMu.Lock()
	c.deviceSerialNo = serialNo
	c.authMu.Unlock()
}

// DeviceSerialNo returns the device serial number.
func (c *Client) DeviceSerialNo() string {
	c.authMu.RLock()
	defer c.authMu.RUnlock()
	return c.deviceSerialNo
}

// SetLanguage sets the language for the auth header (e.g., "SIMPLIFIED_CHINESE").
func (c *Client) SetLanguage(lang string) {
	c.authMu.Lock()
	c.language = lang
	c.authMu.Unlock()
}

// SetDebug enables or disables debug logging of requests and responses.
// Debug output is written to stderr by default.
func (c *Client) SetDebug(enable bool) {
	c.debug = enable
	if enable && c.debugWriter == nil {
		c.debugWriter = os.Stderr
	}
}

// SetDebugWriter sets the writer for debug output.
func (c *Client) SetDebugWriter(w io.Writer) {
	c.debugWriter = w
}

// SetTimezone sets the timezone for the auth header (e.g., "GMT+8:00").
func (c *Client) SetTimezone(tz string) {
	c.authMu.Lock()
	c.timezone = tz
	c.authMu.Unlock()
}

// authHeader builds the ovo-authorization header value.
// Returns empty string when no ticket is set, so the header can be omitted.
func (c *Client) authHeader() string {
	c.authMu.RLock()
	defer c.authMu.RUnlock()
	if c.ticket == "" {
		return ""
	}
	return fmt.Sprintf("%s %s %s %s %s %s %s",
		c.ticket,
		c.goos,
		appVersion,
		c.language,
		c.timezone,
		c.browserEncoded,
		c.deviceSerialNo,
	)
}

func (c *Client) bossURL(path string) string {
	return c.bossBaseURL + path
}

func (c *Client) wwwURL(path string) string {
	return c.wwwBaseURL + path
}

// doBossGET performs a GET request to boss.ovopark.com and unmarshals data into v.
func (c *Client) doBossGET(path string, v any) error {
	return c.doRequest("GET", c.bossURL(path), nil, "application/x-www-form-urlencoded", v)
}

// doBossPOST performs a JSON POST request to boss.ovopark.com.
func (c *Client) doBossPOST(path string, body, v any) error {
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}
	return c.doRequest("POST", c.bossURL(path), bodyBytes, "application/json;charset=UTF-8", v)
}

// doWWWGET performs a GET request to www.ovopark.com.
func (c *Client) doWWWGET(path string, v any) error {
	return c.doRequest("GET", c.wwwURL(path), nil, "application/x-www-form-urlencoded", v)
}

// doWWWPOST performs a JSON POST request to www.ovopark.com.
func (c *Client) doWWWPOST(path string, body, v any) error {
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}
	return c.doRequest("POST", c.wwwURL(path), bodyBytes, "application/json;charset=UTF-8", v)
}

// doRawRequest performs an HTTP request and returns the raw response body.
func (c *Client) doRawRequest(method, urlStr string, body []byte, contentType string) ([]byte, error) {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}

	req, err := http.NewRequest(method, urlStr, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	if err := c.setCommonHeaders(req); err != nil {
		return nil, err
	}

	if contentType != "" && body != nil {
		req.Header.Set("Content-Type", contentType)
	}

	if c.debug {
		c.debugf(">>> %s %s", method, urlStr)
		for k, vs := range req.Header {
			c.debugf(">>> %s: %s", k, strings.Join(vs, "; "))
		}
		if body != nil {
			c.debugf(">>> %s", truncate(body, 2000))
		}
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if c.debug {
		c.debugf("<<< %d %s", resp.StatusCode, resp.Status)
		for k, vs := range resp.Header {
			c.debugf("<<< %s: %s", k, strings.Join(vs, "; "))
		}
		c.debugf("<<< %s", truncate(respBody, 2000))
	}

	return respBody, nil
}

// setCommonHeaders adds the authentication and tracing headers used by the
// web client to req.
func (c *Client) setCommonHeaders(req *http.Request) error {
	req.Header.Set("Accept", "application/json, text/plain, */*")
	if auth := c.authHeader(); auth != "" {
		req.Header.Set("Ovo-Authorization", auth)
	}
	sessionID, traceID, err := genEagleEyeIDs()
	if err != nil {
		return err
	}
	req.Header.Set("eagleeye-sessionid", sessionID)
	req.Header.Set("eagleeye-traceid", traceID)
	req.Header.Set("eagleeye-pappname", eagleEyeAppName)
	return nil
}

// GetNetworkQuality requests the network quality stats URL returned by
// startNewMediaPlay (PlaybackInfo.NetworkQualityQryAddr) and returns the HTTP
// status code. The media server returns 404/410 once the playback session is
// gone, which makes this a useful session-liveness probe.
func (c *Client) GetNetworkQuality(ctx context.Context, addr string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}
	if err := c.setCommonHeaders(req); err != nil {
		return 0, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()
	// Drain a small amount so the connection can be reused; the payload is
	// tiny (a few hundred bytes of JSON).
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, nil
}

func (c *Client) doRequest(method, urlStr string, body []byte, contentType string, v any) error {
	respBody, err := c.doRawRequest(method, urlStr, body, contentType)
	if err != nil {
		return err
	}

	var apiResp APIResponse
	apiResp.Data = v
	if err := json.Unmarshal(respBody, &apiResp); err != nil {
		return fmt.Errorf("unmarshal response: %w (body: %s)", err, truncate(respBody, 200))
	}

	if apiResp.Code != "0" && apiResp.Code != "" {
		return &APIError{
			Code:      apiResp.Code,
			Message:   apiResp.Message,
			RequestID: apiResp.RequestID,
		}
	}

	return nil
}

func (c *Client) debugf(format string, args ...any) {
	if c.debugWriter != nil {
		fmt.Fprintf(c.debugWriter, format+"\n", args...)
	}
}

func truncate(b []byte, n int) []byte {
	if len(b) <= n {
		return b
	}
	trunc := make([]byte, n+3)
	copy(trunc, b[:n])
	copy(trunc[n:], []byte("..."))
	return trunc
}

// APIError represents an error returned by the OvoPark API.
type APIError struct {
	Code      string
	Message   string
	RequestID string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("ovopark API error [%s]: %s (requestId: %s)", e.Code, e.Message, e.RequestID)
}
