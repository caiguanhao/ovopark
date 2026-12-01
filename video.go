package ovopark

import "encoding/json"

// startNewMediaPlayRequest is the payload for starting a new media playback session.
type startNewMediaPlayRequest struct {
	DeviceID           int64  `json:"deviceId"`
	IsSlave            int    `json:"isSlave"`
	RealPlayType       int    `json:"realPlayType"`
	PlayCloudMediaFlag int    `json:"playCloudMediaFlag"`
	Permanent          *bool  `json:"permanent,omitempty"`
	Timeout            *int64 `json:"timeout,omitempty"`
}

// PlaybackOptions controls optional playback-session parameters.
// The web client does not send these; the server then applies a short default
// session lifetime. Permanent requests a long-running push, and Timeout is an
// absolute Unix timestamp at which the stream authorization expires.
type PlaybackOptions struct {
	Permanent bool
	Timeout   int64
}

// GetPlaybackURL starts a new media playback session and returns all stream URLs.
// deviceID is the camera/device ID from ListDevices.
// The returned PlaybackInfo contains FLV, HLS, RTMP, RTSP, and MP4 stream URLs.
// Use TLSFLV or TLSHLS for HTTPS playback.
func (c *Client) GetPlaybackURL(deviceID int64) (*PlaybackInfo, error) {
	return c.GetPlaybackURLWithOptions(deviceID, PlaybackOptions{})
}

// GetPlaybackURLWithOptions is GetPlaybackURL with optional long-push and
// authorization-deadline parameters.
func (c *Client) GetPlaybackURLWithOptions(deviceID int64, opts PlaybackOptions) (*PlaybackInfo, error) {
	req := startNewMediaPlayRequest{
		DeviceID:           deviceID,
		IsSlave:            0,
		RealPlayType:       1,
		PlayCloudMediaFlag: 0,
	}
	if opts.Permanent {
		permanent := true
		req.Permanent = &permanent
	}
	if opts.Timeout > 0 {
		timeout := opts.Timeout
		req.Timeout = &timeout
	}

	var info PlaybackInfo
	if err := c.doBossPOST("/ovopark-device/video/startNewMediaPlay", req, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// PreferredFLVURL returns the HTTPS FLV URL, falling back to plain HTTP FLV.
// Returns "" when no FLV URL is available.
func (p *PlaybackInfo) PreferredFLVURL() string {
	if p == nil {
		return ""
	}
	if p.TLSFLV != "" {
		return p.TLSFLV
	}
	return p.FLV
}

// ParseCostInfo parses the costInfo JSON string from a PlaybackInfo response.
// The costInfo is embedded as a JSON string inside the main response.
func ParseCostInfo(raw string) (*CostInfo, error) {
	var ci CostInfo
	if err := json.Unmarshal([]byte(raw), &ci); err != nil {
		return nil, err
	}
	return &ci, nil
}
