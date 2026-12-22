package openwrt

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"time"
)

var (
	ErrInvalidDeviceIP     = errors.New("openwrt: invalid device IP")
	ErrDeviceIPSubnet      = errors.New("openwrt: address unavailable on device subnet")
	ErrDeviceIPConflict    = errors.New("openwrt: address in use")
	ErrDeviceIPChanged     = errors.New("openwrt: device IP changed")
	ErrDeviceIPUnsupported = errors.New("openwrt: ambiguous or unsupported DHCP reservation")
	ErrDeviceIPRecovery    = errors.New("openwrt: device IP recovery pending")
	ErrDeviceIPBlocked     = fmt.Errorf("%w: check DHCP configuration or recovery record", ErrDeviceIPRecovery)
)

type DeviceIPSubnet struct {
	CIDR    string `json:"cidr"`
	Gateway string `json:"gateway"`
}

type DeviceIPState struct {
	MAC      string           `json:"mac"`
	IP       string           `json:"ip"`
	Revision string           `json:"revision"`
	Subnets  []DeviceIPSubnet `json:"subnets"`
}

// 空串表示解除绑定. 网段, 路由器本机地址和占用情况由保存时的现场数据判定.
func ValidDeviceIP(ip string) bool {
	if ip == "" {
		return true
	}
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is4() || !addr.IsGlobalUnicast() {
		return false
	}
	first := addr.As4()[0]
	return first != 0 && first < 224
}

type deviceIPRecord struct {
	IP string `json:"ip"`
}

func (r deviceIPRecord) valid() bool                     { return ValidDeviceIP(r.IP) }
func (r deviceIPRecord) canSet(next deviceIPRecord) bool { return next.valid() }

// 同一条 host 的名称和租期允许独立修改. 版本只覆盖本次修改的 MAC 和 IPv4.
func (r deviceIPRecord) state(mac string, subnets []DeviceIPSubnet) DeviceIPState {
	return DeviceIPState{mac, r.IP, Revision([]string{mac, "ip", r.IP}), subnets}
}

func (c *Client) deviceIPs() deviceField[deviceIPRecord] {
	return deviceField[deviceIPRecord]{
		client: c, path: c.deviceIPPath, code: deviceIPCode, action: "devices.ip_recovery",
		changed: ErrDeviceIPChanged, conflict: ErrDeviceIPConflict, unsupported: ErrDeviceIPUnsupported,
		pending: ErrDeviceIPRecovery, blocked: ErrDeviceIPBlocked,
	}
}

func (c *Client) DeviceIP(ctx context.Context, mac string) (DeviceIPState, error) {
	mac = DeviceMAC(mac)
	if mac == "" {
		return DeviceIPState{}, ErrInvalidDeviceIP
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	unlock, err := c.lockDeviceDHCP(ctx)
	if err != nil {
		return DeviceIPState{}, err
	}
	defer unlock()
	current, err := c.deviceIPs().read(ctx, mac)
	if err != nil {
		return DeviceIPState{}, err
	}
	subnets, err := c.deviceIPNetworks(ctx, mac, "")
	return current.state(mac, subnets), err
}

func (c *Client) SetDeviceIP(ctx context.Context, mac, revision, ip string) (DeviceIPState, error) {
	mac = DeviceMAC(mac)
	if mac == "" || !ValidRevision(revision) || !ValidDeviceIP(ip) {
		return DeviceIPState{}, ErrInvalidDeviceIP
	}
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	unlock, err := c.lockDeviceDHCP(ctx)
	if err != nil {
		return DeviceIPState{}, err
	}
	defer unlock()
	field := c.deviceIPs()
	if err := field.resume(ctx); err != nil {
		return DeviceIPState{}, err
	}
	before, err := field.read(ctx, mac)
	if err != nil {
		return DeviceIPState{}, err
	}
	stale := before.state(mac, nil).Revision != revision
	// 过期请求先展示实际配置. 解除绑定和幂等保存也适用于原网段已经停用的设备.
	check := ip
	if stale || before.IP == ip {
		check = ""
	}
	subnets, err := c.deviceIPNetworks(ctx, mac, check)
	if err != nil {
		return DeviceIPState{}, err
	}
	if stale {
		return before.state(mac, subnets), ErrDeviceIPChanged
	}
	if before.IP == ip {
		return before.state(mac, subnets), nil
	}
	actual, err := field.apply(ctx, deviceChange[deviceIPRecord]{mac, before, deviceIPRecord{ip}})
	if err != nil && !errors.Is(err, ErrDeviceIPChanged) {
		return DeviceIPState{}, err
	}
	return actual.state(mac, subnets), err
}

func (c *Client) RecoverDeviceIP(ctx context.Context) error {
	return c.deviceIPs().recover(ctx)
}
