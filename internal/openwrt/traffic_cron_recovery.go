package openwrt

import (
	"context"
	"path/filepath"
)

const trafficReload = "capybara-traffic-reload-v1\n"

func (m cronManager) trafficMarker() string {
	return filepath.Join(filepath.Dir(m.path), ".capybara-traffic.pending")
}

func (m cronManager) trafficPending() (bool, error) {
	return managedCronPending(m.trafficMarker(), trafficReload)
}

func (m cronManager) commitTraffic(ctx context.Context, job cronChange) error {
	return m.commitManagedCron(ctx, job, m.trafficMarker(), trafficReload)
}
