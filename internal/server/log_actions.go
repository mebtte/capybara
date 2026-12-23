package server

import (
	"net/http"
	"strings"
)

// 仅使用固定动作名. 请求路径、查询串、正文和 Cookie 都留在业务处理函数内.
var operations = map[string]string{
	"GET /dns-stats": "hosts.list", "POST /dns-stats": "hosts.save",
	"GET /dns-rules": "hosts.list", "POST /dns-rules": "hosts.save", "GET /dns-rules/lookup": "hosts.list",
	"GET /dns-subscriptions/sync": "hosts.list", "POST /dns-subscriptions/sync": "hosts.sync",
	"GET /tasks": "tasks.read", "POST /tasks/detail": "tasks.read", "POST /tasks/preview": "tasks.preview",
	"POST /tasks/save": "tasks.save", "POST /tasks/delete": "tasks.delete", "POST /tasks/run": "tasks.run", "POST /tasks/repair": "tasks.repair",
	"POST /tasks/history": "tasks.history", "POST /tasks/output": "tasks.history",
	"GET /tasks/backup": "tasks.read", "POST /tasks/backup": "tasks.backup",
	"POST /tasks/remote": "tasks.remote", "POST /tasks/restore": "tasks.restore",
	"GET /webdav": "service.settings", "POST /webdav": "service.webdav",
	"GET /proxy/rules-sync": "proxy.read", "POST /proxy/rules-sync": "proxy.sync",
	"GET /hosts/sync": "hosts.list", "POST /hosts/sync": "hosts.sync",
	"GET /proxy": "proxy.read", "POST /proxy": "proxy.edit", "POST /proxy/upload": "proxy.upload",
	"GET ": "system.status", "POST ": "auth.login", "DELETE ": "auth.logout",
	"GET /hostname": "system.hostname_read", "PUT /hostname": "system.hostname",
	"GET /timezone": "system.zones", "PUT /timezone": "system.timezone",
	"POST /reboot": "reboot.manual", "POST /tasks/reboot": "reboot.manual", "GET /power-history": "reboot.history",
	"GET /hosts": "hosts.list", "PUT /hosts": "hosts.save", "GET /devices": "devices.list",
	"GET /doh": "dns.read", "GET /doh/setup": "dns.read", "POST /doh/setup": "dns.setup", "POST /doh/test": "dns.test",
	"POST /device-forget": "devices.forget", "PUT /device-alias": "devices.alias",
	"GET /device-hostname": "devices.hostname_read", "PUT /device-hostname": "devices.hostname",
	"GET /device-ip": "devices.ip_read", "PUT /device-ip": "devices.ip",
	"GET /device-blocks": "devices.blocks", "PUT /device-blocks": "devices.block",
	"GET /device-limits": "devices.limits", "PUT /device-limits": "devices.limit", "GET /device-traffic": "traffic.read",
	"GET /proxy-traffic":   "traffic.read",
	"GET /device-rates":    "traffic.read",
	"GET /traffic-reset":   "traffic.baseline",
	"POST /traffic-reset":  "traffic.reset",
	"GET /traffic-archive": "traffic.archive_status", "POST /traffic-archive": "traffic.repair",
	"PUT /wifi-radio":   "wifi.radio",
	"POST /wifi-health": "wifi.health",
	"GET /wifi":         "wifi.list", "POST /wifi": "wifi.add", "PUT /wifi": "wifi.access", "PATCH /wifi": "wifi.update", "DELETE /wifi": "wifi.delete",
	"GET /speed": "speed.test", "POST /speed": "speed.test", "GET /traffic-setup": "traffic.status", "POST /traffic-setup": "traffic.setup",
	"GET /logs": "service.logs", "PUT /logs": "service.debug",
	"GET /settings": "service.settings", "PUT /settings": "service.port",
	"GET /recovery": "system.recovery_status", "POST /recovery": "system.recovery_retry",
	"GET /update": "service.updates", "POST /update": "service.update",
	"GET /firmware": "system.firmware_status", "POST /firmware": "system.firmware_update",
}

func requestAction(r *http.Request) string {
	if path, ok := strings.CutPrefix(r.URL.Path, sessionPath); ok {
		if name := operations[r.Method+" "+path]; name != "" {
			return name
		}
	}
	return "http.request"
}

func setAction(w http.ResponseWriter, action string) {
	if event, ok := w.(*auditResponse); ok {
		event.action = action
	}
}

func failureReason(action string, status int) string {
	traffic := action == "traffic.read" || action == "traffic.reset"
	deviceIP := action == "devices.ip" || action == "devices.ip_read"
	blocks := action == "devices.blocks" || action == "devices.block" || action == "devices.unblock"
	wireless := strings.HasPrefix(action, "wifi.") || blocks
	switch status {
	case 401:
		return "unauthorized"
	case 403:
		return "forbidden"
	case 404:
		return "missing"
	case 405:
		return "method"
	case 409:
		if deviceIP {
			return "device_ip_conflict"
		}
		if action == "system.hostname" {
			return "hostname_unconfirmed"
		}
		if action == "system.timezone" {
			return "timezone_pending"
		}
		if action == "devices.limit" {
			return "config_changed"
		}
		if traffic {
			return "daily"
		}
		return "conflict"
	case 412:
		if traffic {
			return "traffic_mismatch"
		}
		return "conflict"
	case 413:
		return "large"
	case 416:
		if deviceIP {
			return "device_ip_subnet"
		}
	case 422:
		if blocks {
			return "mac_filter"
		}
		if strings.HasPrefix(action, "wifi.") {
			return "shared"
		}
		return "incompatible"
	case 423:
		if action == "reboot.manual" || strings.HasPrefix(action, "system.firmware_") {
			return "busy"
		}
		return "conflict"
	case 424:
		if action == "service.check" || action == "service.download" {
			return "proxy"
		}
		if deviceIP {
			return "device_ip_pending"
		}
		if action == "devices.hostname" || action == "devices.hostname_read" {
			return "device_hostname_pending"
		}
		if wireless {
			return "config_changed"
		}
		if traffic {
			return "not_installed"
		}
		return "unavailable"
	case 429:
		return "limited"
	case 500:
		if traffic {
			return "database"
		}
		if wireless || action == "reboot.save" {
			return "rollback"
		}
		return "unknown"
	case 502:
		if action == "system.timezone" {
			return "cron_restart"
		}
		if traffic {
			return "stopped"
		}
		return "response"
	case 503:
		return "unavailable"
	case 504:
		return "timeout"
	case 507:
		if traffic {
			return "traffic_checkpoint"
		}
	}
	if status >= 500 {
		return "unknown"
	}
	return "invalid"
}
