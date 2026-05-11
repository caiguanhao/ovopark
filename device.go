package ovopark

import (
	"encoding/json"
	"errors"
	"strconv"
)

// ErrDeviceNotFound is returned by GetDevice when no device matches the given ID.
var ErrDeviceNotFound = errors.New("device not found")

// ListDevices lists all cameras/devices for a given store.
// deptID is the store/Department ID from ListStores or GetStoreTree.
func (c *Client) ListDevices(deptID int64) ([]Device, error) {
	path := "/ovopark-device/device-new/deptDeviceList?deptId=" + strconv.FormatInt(deptID, 10)

	var result json.RawMessage
	if err := c.doWWWGET(path, &result); err != nil {
		return nil, err
	}

	var devices []Device
	if err := json.Unmarshal(result, &devices); err != nil {
		return nil, err
	}
	return devices, nil
}

// GetDevice returns a single device by ID.
func (c *Client) GetDevice(deptID, deviceID int64) (*Device, error) {
	devices, err := c.ListDevices(deptID)
	if err != nil {
		return nil, err
	}
	for i := range devices {
		if devices[i].DeviceID == deviceID {
			return &devices[i], nil
		}
	}
	return nil, ErrDeviceNotFound
}

// GetShopCountStatics returns shop and device count statistics for a group.
func (c *Client) GetShopCountStatics(groupID int64) (json.RawMessage, error) {
	path := "/ovopark-device/departments/getShopCountStatics?groupId=" + strconv.FormatInt(groupID, 10)
	var result json.RawMessage
	if err := c.doBossGET(path, &result); err != nil {
		return nil, err
	}
	return result, nil
}
