package main

import (
	"context"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

const statusSampleCommand = "sample-status"

func runStatusSample(path string) error {
	if err := openwrt.CheckStatusHistoryTarget(path); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	counters, point := openwrt.New().StatusSample(ctx, time.Now())
	return store.RecordStatusSample(ctx, path, counters, point)
}
