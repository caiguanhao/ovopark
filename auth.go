package ovopark

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
)

// TokenData is the structure serialized to the token file.
type TokenData struct {
	Token          string `json:"token"`
	DeviceSerialNo string `json:"deviceSerialNo"`
	UserID         int64  `json:"userId"`
	UserName       string `json:"userName"`
	EnterpriseID   int64  `json:"enterpriseId"`
}

// LoadToken loads authentication state from a file.
// Returns the saved token data on success, or an error.
func (c *Client) LoadToken(path string) (*TokenData, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var td TokenData
	if err := json.Unmarshal(data, &td); err != nil {
		return nil, err
	}
	c.authMu.Lock()
	c.ticket = td.Token
	c.deviceSerialNo = td.DeviceSerialNo
	c.authMu.Unlock()
	return &td, nil
}

// SaveToken saves the current authentication state to a file.
func (c *Client) SaveToken(path string, info *UserInfo) error {
	c.authMu.RLock()
	td := TokenData{
		Token:          c.ticket,
		DeviceSerialNo: c.deviceSerialNo,
		UserID:         info.ID,
		UserName:       info.UserName,
		EnterpriseID:   info.EnterpriseID,
	}
	c.authMu.RUnlock()
	data, err := json.MarshalIndent(td, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

// LoginRequest is the payload for the login API.
type LoginRequest struct {
	UserName       string `json:"userName"`
	Password       string `json:"password"`
	LoginType      int    `json:"loginType"`
	DeviceSerialNo string `json:"deviceSerialNo"`
	DeviceName     string `json:"deviceName"`
	NationalCode   string `json:"nationalCode"`
}

type loginResponse struct {
	Token          string `json:"token"`
	DeviceSerialNo string `json:"deviceSerialNo"`
	UserID         int64  `json:"userId"`
	GroupID        int64  `json:"groupId"`
	UserName       string `json:"userName"`
	EnterpriseID   int64  `json:"enterpriseId"`
	Result         string `json:"result"`
	ErrorDesc      string `json:"errordescription"`
}

// InitSession visits the login page to obtain cookies (deviceSerialNo, etc.).
// Call this before Login to establish a session.
func (c *Client) InitSession() error {
	resp, err := c.httpClient.Get(c.wwwURL("/login"))
	if err != nil {
		return fmt.Errorf("init session: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return fmt.Errorf("init session: HTTP %d", resp.StatusCode)
	}

	if value := c.cookieValue("ovo_deviceSerialNo"); value != "" {
		c.authMu.Lock()
		c.deviceSerialNo = value
		c.authMu.Unlock()
	}
	return nil
}

// cookieValue returns the value of the named cookie, or "" if absent.
func (c *Client) cookieValue(name string) string {
	for _, cookie := range c.httpClient.Jar.Cookies(c.wwwParsedURL) {
		if cookie.Name == name && cookie.Value != "" {
			return cookie.Value
		}
	}
	return ""
}

// HashPassword returns the MD5 hex digest of the password.
func HashPassword(password string) string {
	h := md5.Sum([]byte(password))
	return hex.EncodeToString(h[:])
}

// Login authenticates with username and password.
// InitSession should be called first to obtain a deviceSerialNo.
func (c *Client) Login(req LoginRequest) (*UserInfo, error) {
	var loginResp loginResponse
	if err := c.doWWWPOST("/api/ovopark-privilege/user/login", req, &loginResp); err != nil {
		return nil, err
	}

	if loginResp.Result != "true" {
		errDesc := loginResp.ErrorDesc
		if errDesc == "" {
			errDesc = loginResp.Result
		}
		return nil, &LoginError{Result: loginResp.Result, Description: errDesc}
	}

	ticket := loginResp.Token
	if ticket == "" {
		ticket = c.cookieValue("ovo_ticket")
	}
	serialNo := loginResp.DeviceSerialNo
	if serialNo == "" {
		serialNo = c.cookieValue("ovo_deviceSerialNo")
	}
	c.authMu.Lock()
	c.ticket = ticket
	c.deviceSerialNo = serialNo
	c.authMu.Unlock()

	return &UserInfo{
		ID:           loginResp.UserID,
		UserName:     loginResp.UserName,
		GroupID:      loginResp.GroupID,
		EnterpriseID: loginResp.EnterpriseID,
	}, nil
}

// LoginError represents a login failure from the API.
type LoginError struct {
	Result      string
	Description string
}

func (e *LoginError) Error() string {
	if e.Description != "" {
		return e.Description
	}
	return "login failed: " + e.Result
}

// RefreshToken refreshes the authentication ticket.
// It is safe to call concurrently; refreshes are serialized.
func (c *Client) RefreshToken() error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()

	c.authMu.RLock()
	ticket := c.ticket
	c.authMu.RUnlock()

	var resp struct {
		Token string `json:"token"`
	}
	if err := c.doWWWGET("/api/ovopark-privilege/user/reFreshToken?token="+ticket, &resp); err != nil {
		return err
	}
	if resp.Token != "" {
		c.authMu.Lock()
		c.ticket = resp.Token
		c.authMu.Unlock()
	}
	return nil
}

// GetMyInfo returns the current user's information.
func (c *Client) GetMyInfo() (*UserInfo, error) {
	var info UserInfo
	if err := c.doBossGET("/ovopark-organize/enterprise/getMyInfo", &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// GetUserEnterpriseList returns the list of enterprises for the current user.
func (c *Client) GetUserEnterpriseList() ([]json.RawMessage, error) {
	var enterprises []json.RawMessage
	if err := c.doBossGET("/ovopark-organize/enterprise/getUserEnterpriseList?showAudit=1", &enterprises); err != nil {
		return nil, err
	}
	return enterprises, nil
}

// GeetestRegisterResponse is returned by the GeeTest register API.
type GeetestRegisterResponse struct {
	Success    int    `json:"success"`
	GT         string `json:"gt"`
	Challenge  string `json:"challenge"`
	NewCaptcha bool   `json:"new_captcha"`
}

// RegisterGeetest initializes a GeeTest CAPTCHA session.
func (c *Client) RegisterGeetest() (*GeetestRegisterResponse, error) {
	var result GeetestRegisterResponse
	req := map[string]string{"type": "pc"}
	if err := c.doWWWPOST("/api/ovopark-privilege/gt/register", req, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// SetCookies sets auth from a cookie map.
func (c *Client) SetCookies(cookies map[string]string) {
	c.authMu.Lock()
	defer c.authMu.Unlock()
	if ticket, ok := cookies["ovo_ticket"]; ok {
		c.ticket = ticket
	}
	if serial, ok := cookies["ovo_deviceSerialNo"]; ok {
		c.deviceSerialNo = serial
	}
}

// SimpleLogin logs in via the loginByToken.action endpoint (no CAPTCHA required).
// Returns the raw response for inspection.
func (c *Client) SimpleLogin(username, password string) (map[string]any, error) {
	body := url.Values{}
	body.Set("username", username)
	body.Set("password", password)

	respBody, err := c.doRawRequest("POST", c.wwwURL("/loginByToken.action"),
		[]byte(body.Encode()), "application/x-www-form-urlencoded")
	if err != nil {
		return nil, err
	}

	var result map[string]any
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, err
	}
	return result, nil
}

// HTTPClient returns the underlying HTTP client for cookie management.
func (c *Client) HTTPClient() *http.Client {
	return c.httpClient
}
