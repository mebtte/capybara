//go:build !linux

package openwrt

import "context"

func watchNetworkDevices(ctx context.Context, emit func(DeviceEvent)) error {
	<-ctx.Done()
	return ctx.Err()
}
