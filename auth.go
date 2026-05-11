package ovopark

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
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
	c.ticket = td.Token
	c.deviceSerialNo = td.DeviceSerialNo
	return &td, nil
}

// SaveToken saves the current authentication state to a file.
func (c *Client) SaveToken(path string, info *UserInfo) error {
	td := TokenData{
		Token:          c.ticket,
		DeviceSerialNo: c.deviceSerialNo,
		UserID:         info.ID,
		UserName:       info.UserName,
		EnterpriseID:   info.EnterpriseID,
	}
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
		return err
	}
	resp.Body.Close()

	c.extractDeviceSerialNo()
	return nil
}

func (c *Client) extractDeviceSerialNo() {
	u, _ := url.Parse(c.wwwBaseURL)
	for _, cookie := range c.httpClient.Jar.Cookies(u) {
		if cookie.Name == "ovo_deviceSerialNo" && cookie.Value != "" {
			c.deviceSerialNo = cookie.Value
		}
	}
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

	c.ticket = loginResp.Token
	if c.ticket == "" {
		c.extractTicketFromCookies()
	}
	c.deviceSerialNo = loginResp.DeviceSerialNo
	if c.deviceSerialNo == "" {
		c.extractDeviceSerialNo()
	}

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

func (c *Client) extractTicketFromCookies() {
	u, _ := url.Parse(c.wwwBaseURL)
	for _, cookie := range c.httpClient.Jar.Cookies(u) {
		if cookie.Name == "ovo_ticket" && cookie.Value != "" {
			c.ticket = cookie.Value
		}
	}
}

// RefreshToken refreshes the authentication ticket.
// Call this periodically to keep the session alive.
func (c *Client) RefreshToken() error {
	var resp struct {
		Ticket string `json:"ticket"`
	}
	if err := c.doWWWPOST("/api/ovopark-privilege/user/reFreshToken", nil, &resp); err != nil {
		return err
	}
	if resp.Ticket != "" {
		c.ticket = resp.Ticket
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
