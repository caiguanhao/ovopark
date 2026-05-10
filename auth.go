package ovopark

import (
	"encoding/json"
	"net/http"
)

// LoginRequest is the payload for the login API.
type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	// Captcha fields — GeeTest response. Required for login.
	GeetestChallenge string `json:"geetest_challenge,omitempty"`
	GeetestValidate  string `json:"geetest_validate,omitempty"`
	GeetestSeccode   string `json:"geetest_seccode,omitempty"`
}

type loginResponse struct {
	Ticket         string `json:"ticket"`
	DeviceSerialNo string `json:"deviceSerialNo"`
	UserID         int64  `json:"userId"`
	GroupID        int64  `json:"groupId"`
	UserName       string `json:"userName"`
}

// Login authenticates with username and password.
// The GeeTest CAPTCHA must be solved first externally and passed via req.
// For automated use, prefer setting the ticket directly with SetTicket().
func (c *Client) Login(req LoginRequest) (*UserInfo, error) {
	var loginResp loginResponse
	if err := c.doWWWPOST("/api/ovopark-privilege/user/login", req, &loginResp); err != nil {
		return nil, err
	}

	c.ticket = loginResp.Ticket
	c.deviceSerialNo = loginResp.DeviceSerialNo

	return &UserInfo{
		ID:        loginResp.UserID,
		UserName:  loginResp.UserName,
		GroupID:   loginResp.GroupID,
		GroupName: "",
	}, nil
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

// SetCookies sets cookies from a login session directly.
// This is useful when you have the cookies from a browser session.
// Pass the cookie map directly, e.g., {"ovo_ticket": "...", "ovo_deviceSerialNo": "..."}.
func (c *Client) SetCookies(cookies map[string]string) {
	if ticket, ok := cookies["ovo_ticket"]; ok {
		c.ticket = ticket
	}
	if serial, ok := cookies["ovo_deviceSerialNo"]; ok {
		c.deviceSerialNo = serial
	}
}

// HTTPClient returns the underlying HTTP client for cookie management.
func (c *Client) HTTPClient() *http.Client {
	return c.httpClient
}
