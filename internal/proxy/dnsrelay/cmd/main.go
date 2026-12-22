// 独立程序由 OpenWrt procd 管理, 只读取代理自己的运行时策略.
package main

import (
	"context"
	"os"

	"capybara/internal/proxy/dnsrelay"
)

func main() {
	if err := dnsrelay.RunAt(context.Background(), "/opt/capybara-proxy", "/var/run/capybara-proxy"); err != nil {
		os.Exit(1)
	}
}
