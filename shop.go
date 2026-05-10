package ovopark

import (
	"encoding/json"
	"strconv"
)

// getNewDepartmentsRequest is the payload for the store listing API.
type getNewDepartmentsRequest struct {
	EnterpriseID     int64   `json:"enterpriseId"`
	PageNumber       int     `json:"pageNumber"`
	PageSize         int     `json:"pageSize"`
	DeptName         string  `json:"deptName"`
	LinkType         int     `json:"linkType"`
	NodeIDs          []int64 `json:"nodeIds"`
	OpenStatusList   []int   `json:"openStatusList"`
	DepartmentType   []int   `json:"departmentType"`
	IsHasDeviceNum   *int    `json:"isHasDeviceNum"`
	FilterCloseStore bool    `json:"fiflterCloseStore"` // sic — the API has a typo
	ShowSuperDep     bool    `json:"showSuperDep"`
}

// ListStores lists all stores in the enterprise (paginated).
// enterpriseID can be 0 to use the default enterprise from the session.
// Returns up to pageSize stores. Use pageSize=0 for default (200).
func (c *Client) ListStores(enterpriseID int64, pageNumber, pageSize int) ([]Store, int64, error) {
	if pageSize <= 0 {
		pageSize = 200
	}
	if pageNumber <= 0 {
		pageNumber = 1
	}

	req := getNewDepartmentsRequest{
		EnterpriseID:     enterpriseID,
		PageNumber:       pageNumber,
		PageSize:         pageSize,
		DeptName:         "",
		LinkType:         0,
		NodeIDs:          nil,
		OpenStatusList:   []int{},
		DepartmentType:   []int{},
		IsHasDeviceNum:   nil,
		FilterCloseStore: false,
		ShowSuperDep:     false,
	}

	var result storeListResponse
	if err := c.doBossPOST("/ovopark-organize/departments/getNewDepartments", req, &result); err != nil {
		return nil, 0, err
	}

	return result.Rows, result.Total, nil
}

// getSimpleDepartmentsTreeRequest is the payload for the tree API.
type getSimpleDepartmentsTreeRequest struct {
	GroupID        int64  `json:"groupId"`
	OrderByTime    bool   `json:"orderByTime"`
	OrderByAsc     bool   `json:"orderByAsc"`
	IsAddDevNode   int    `json:"isAddDevNode"`
	ShowType       int    `json:"showType"`
	IsQueryAll     int    `json:"isQueryAll"`
	ModuleID       int    `json:"moduleId"`
	ShowClosedShop bool   `json:"showClosedShop"`
	ShowShopCount  bool   `json:"showShopCount"`
	ID             string `json:"id"`
}

// GetStoreTree returns the store/department tree with device counts and coordinates.
// groupID is the enterprise group ID. Pass the root node ID or empty string to start from root.
func (c *Client) GetStoreTree(groupID int64, nodeID string) ([]TreeNode, error) {
	id := nodeID
	if id == "" {
		id = "G_" + formatInt(groupID)
	}

	req := getSimpleDepartmentsTreeRequest{
		GroupID:        groupID,
		OrderByTime:    false,
		OrderByAsc:     true,
		IsAddDevNode:   1,
		ShowType:       5,
		IsQueryAll:     1,
		ModuleID:       2,
		ShowClosedShop: true,
		ShowShopCount:  true,
		ID:             id,
	}

	var result json.RawMessage
	if err := c.doBossPOST("/ovopark-organize/treeNode/getSimpleDepartmentsTree", req, &result); err != nil {
		return nil, err
	}

	// The API sometimes returns a wrapped array inside "data", sometimes directly.
	// Try both formats.
	var nodes []TreeNode
	if err := json.Unmarshal(result, &nodes); err == nil {
		return nodes, nil
	}
	return nodes, json.Unmarshal(result, &nodes)
}

// GetStoreCountByLocation returns store counts grouped by location for map display.
func (c *Client) GetStoreCountByLocation(groupID int64) (json.RawMessage, error) {
	var result json.RawMessage
	path := "/ovopark-organize/departments/getDepNumByLocation?groupId=" + formatInt(groupID)
	if err := c.doBossGET(path, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func formatInt(n int64) string {
	return strconv.FormatInt(n, 10)
}
