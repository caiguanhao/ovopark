package ovopark

import "encoding/json"

// startNewMediaPlayRequest is the payload for starting a new media playback session.
type startNewMediaPlayRequest struct {
	DeviceID           int64 `json:"deviceId"`
	IsSlave            int   `json:"isSlave"`
	RealPlayType       int   `json:"realPlayType"`
	PlayCloudMediaFlag int   `json:"playCloudMediaFlag"`
}

// GetPlaybackURL starts a new media playback session and returns all stream URLs.
// deviceID is the camera/device ID from ListDevices.
// The returned PlaybackInfo contains FLV, HLS, RTMP, RTSP, and MP4 stream URLs.
// Use TLSFLV or TLSHLS for HTTPS playback.
func (c *Client) GetPlaybackURL(deviceID int64) (*PlaybackInfo, error) {
	req := startNewMediaPlayRequest{
		DeviceID:           deviceID,
		IsSlave:            0,
		RealPlayType:       1,
		PlayCloudMediaFlag: 0,
	}

	var info PlaybackInfo
	if err := c.doBossPOST("/ovopark-device/video/startNewMediaPlay", req, &info); err != nil {
		return nil, err
	}
	return &info, nil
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
