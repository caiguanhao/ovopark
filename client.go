package ovopark

import (
	"bytes"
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

func genRandomHex(n int) string {
	b := make([]byte, n/2+1)
	rand.Read(b)
	return hex.EncodeToString(b)[:n]
}

// Client is the OvoPark API client.
type Client struct {
	httpClient     *http.Client
	bossBaseURL    string
	wwwBaseURL     string
	ticket         string
	deviceSerialNo string
	language       string
	timezone       string
	goos           string
	browserEncoded string
	debug          bool
	debugWriter    io.Writer
}

// NewClient creates a new Client with default settings.
func NewClient() *Client {
	jar, _ := cookiejar.New(nil)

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
		language:       defaultLanguage,
		timezone:       defaultTimezone,
		goos:           osName,
		browserEncoded: url.QueryEscape("Chrome浏览器"),
	}
}

// SetHTTPClient overrides the default HTTP client.
func (c *Client) SetHTTPClient(hc *http.Client) {
	c.httpClient = hc
}

// SetTicket sets the authentication ticket (ovo_ticket).
func (c *Client) SetTicket(ticket string) {
	c.ticket = ticket
}

// SetDeviceSerialNo sets the device serial number (ovo_deviceSerialNo).
func (c *Client) SetDeviceSerialNo(serialNo string) {
	c.deviceSerialNo = serialNo
}

// DeviceSerialNo returns the device serial number.
func (c *Client) DeviceSerialNo() string {
	return c.deviceSerialNo
}

// SetLanguage sets the language for the auth header (e.g., "SIMPLIFIED_CHINESE").
func (c *Client) SetLanguage(lang string) {
	c.language = lang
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
	c.timezone = tz
}

// authHeader builds the ovo-authorization header value.
// Returns empty string when no ticket is set, so the header can be omitted.
func (c *Client) authHeader() string {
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

// doBossPOSTForm performs a form-encoded POST request to boss.ovopark.com.
func (c *Client) doBossPOSTForm(path string, form url.Values, v any) error {
	return c.doRequest("POST", c.bossURL(path), []byte(form.Encode()), "application/x-www-form-urlencoded", v)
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

func (c *Client) doRequest(method, urlStr string, body []byte, contentType string, v any) error {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}

	req, err := http.NewRequest(method, urlStr, bodyReader)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("Accept", "application/json, text/plain, */*")
	if auth := c.authHeader(); auth != "" {
		req.Header.Set("ovo-authorization", auth)
	}
	req.Header.Set("eagleeye-sessionid", genRandomHex(24))
	req.Header.Set("eagleeye-traceid", genRandomHex(32))
	req.Header.Set("eagleeye-pappname", eagleEyeAppName)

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
		return fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}

	if c.debug {
		c.debugf("<<< %d %s", resp.StatusCode, resp.Status)
		for k, vs := range resp.Header {
			c.debugf("<<< %s: %s", k, strings.Join(vs, "; "))
		}
		c.debugf("<<< %s", truncate(respBody, 2000))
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

// doRawRequest performs an HTTP request and returns the raw response body.
// Unlike doRequest, it does NOT wrap the response in APIResponse.
func (c *Client) doRawRequest(method, urlStr string, body []byte, contentType string) ([]byte, error) {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}

	req, err := http.NewRequest(method, urlStr, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("Accept", "application/json, text/plain, */*")
	if auth := c.authHeader(); auth != "" {
		req.Header.Set("ovo-authorization", auth)
	}
	req.Header.Set("eagleeye-sessionid", genRandomHex(24))
	req.Header.Set("eagleeye-traceid", genRandomHex(32))
	req.Header.Set("eagleeye-pappname", eagleEyeAppName)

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

func (c *Client) debugf(format string, args ...any) {
	if c.debugWriter != nil {
		fmt.Fprintf(c.debugWriter, format+"\n", args...)
	}
}

func truncate(b []byte, n int) string {
	if len(b) <= n {
		return string(b)
	}
	return string(b[:n]) + "..."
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
