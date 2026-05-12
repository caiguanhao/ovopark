package ovopark

// APIResponse is the standard API response envelope.
type APIResponse struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Data      any    `json:"data"`
	RequestID string `json:"requestId"`
	CostInfo  string `json:"costInfo,omitempty"`
	IsError   bool   `json:"isError"`
}

// Store represents a store/shop from getNewDepartments.
type Store struct {
	ID                 int64   `json:"id"`
	Name               string  `json:"name"`
	Address            string  `json:"address"`
	Longitude          float64 `json:"longitude"`
	Latitude           float64 `json:"latitude"`
	CountryCode        string  `json:"countryCode"`
	Location           string  `json:"location"`
	CreateTime         string  `json:"createTime"`
	DeviceRegisterTime string  `json:"deviceRegisterTime"`
	VideoCount         int     `json:"videocount"`
	DevCount           int     `json:"devCount"`
	GroupID            int64   `json:"groupId"`
	OrganizeID         int64   `json:"organizeId"`
	OrganizeName       string  `json:"organizeName"`
	DepartmentType     *int    `json:"departmentType"`
	ZLevel             int     `json:"zLevel"`
	IPCCountLimit      int     `json:"ipcCountLimit"`
	IPCCurrentCount    int     `json:"ipcCurrentCount"`
}

// storeListResponse is the paginated response wrapper.
type storeListResponse struct {
	Total int64   `json:"total"`
	Rows  []Store `json:"rows"`
}

// TreeNode represents a department/store node in the tree.
type TreeNode struct {
	ID          string        `json:"id"`
	PID         string        `json:"pid"`
	Text        string        `json:"text"`
	DeviceCount int           `json:"deviceCount"`
	Children    []TreeNode    `json:"children"`
	Attributes  TreeNodeAttrs `json:"attributes"`
}

// TreeNodeAttrs holds location metadata for tree nodes.
type TreeNodeAttrs struct {
	Level     int     `json:"level"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	TimeZone  int     `json:"timeZone"`
}

// Device represents a camera from deptDeviceList.
type Device struct {
	GroupID                  int64  `json:"groupId"`
	DeptID                   int64  `json:"deptId"`
	DeviceID                 int64  `json:"deviceId"`
	DeviceStatusID           int64  `json:"deviceStatusId"`
	Online                   int    `json:"online"`
	DeviceName               string `json:"deviceName"`
	Name                     string `json:"name"`
	ID                       int64  `json:"id"`
	SupportMultiPlay         int    `json:"supportMultiPlay"`
	CanPtzFlag               int    `json:"canPtzFlag"`
	AccessType               int    `json:"accessType"`
	SettingEnable            int    `json:"settingEnable"`
	DevIcon                  string `json:"devIcon"`
	ThumbURL                 string `json:"thumbUrl"`
	MainIPC                  int    `json:"mainIpc"`
	ThirdPartType            int    `json:"thirdPartType"`
	DType                    int    `json:"dtype"`
	Status                   int    `json:"status"`
	PtzEnable                int    `json:"ptzEnable"`
	SupportVideoPlayback     int    `json:"supportVideoPlayback"`
	SupportDownloadCallBack  int    `json:"supportDownloadCallBackFlag"`
	SlaveFlag                int    `json:"slaveFlag"`
}

// PlaybackInfo contains all stream URLs for a camera from startNewMediaPlay.
type PlaybackInfo struct {
	PlayType           int    `json:"playType"`
	DeviceID           int64  `json:"deviceId"`
	Name               string `json:"name"`
	FLV                string `json:"flv"`
	FLVLocal           string `json:"flvLocal"`
	TLSFLV             string `json:"tlsflv"`
	TLSHLS             string `json:"tlshls"`
	HLS                string `json:"hls"`
	HLSFmp4            string `json:"hlsFmp4"`
	RTMP               string `json:"rtmp"`
	RTSP               string `json:"rtsp"`
	RTSPLocal          string `json:"rtspLocal"`
	URL                string `json:"url"`
	VEncodingName      string `json:"vencodingName"`
	MP4                string `json:"mp4"`
	TLSMP4             string `json:"tlsMp4"`
	M4A                string `json:"m4a"`
	TLSM4A             string `json:"tlsM4a"`
	VWidth             *int   `json:"vwidth"`
	VHeight            *int   `json:"vheight"`
	DMSToken           string `json:"dmsToken"`
	YSToken            string `json:"ysToken"`
	YSMac              string `json:"ysMac"`
	YSChannel          *int   `json:"ysChannel"`
	ASampleRate        int    `json:"asamplerate"`
	AEncodingName      string `json:"aencodingname"`
	AEnabled           bool   `json:"aenabled"`
	FPS                *int   `json:"fps"`
	MJPEG              string `json:"mjpeg"`
	TLSMJPEG           string `json:"tlsmjpeg"`
	SessionID             string `json:"sessionId"`
	MainDeviceType        string `json:"mainDeviceType"`
	MainDeviceVersion     string `json:"mainDeviceVersion"`
	NewMediaType          bool   `json:"newMediaType"`
	NetworkQualityQryAddr string `json:"networkQualityQryAddr"`
}

// CostInfo is parsed from the costInfo JSON string in video responses.
type CostInfo struct {
	CanPlay       bool   `json:"canPlay"`
	AuthType      string `json:"authType"`
	AllowDuration int    `json:"allowDuration"`
	FirstModule   string `json:"firstModule"`
	IsExpired     bool   `json:"isExpired"`
	DeptID        int64  `json:"deptId"`
}

// UserInfo represents the authenticated user.
type UserInfo struct {
	ID           int64  `json:"id"`
	UserName     string `json:"userName"`
	GroupID      int64  `json:"groupId"`
	GroupName    string `json:"groupName"`
	EnterpriseID int64  `json:"enterpriseId"`
}
