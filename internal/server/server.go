package server

import (
	"context"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"capybara/internal/diagnostics"
	"capybara/internal/dnsconfig"
	"capybara/internal/dnsrules/platform"
	dnsruntime "capybara/internal/dnsrules/runtime"
	"capybara/internal/dnsstats"
	"capybara/internal/openwrt"
	"capybara/internal/proxy"
	"capybara/internal/rulesync"
	"capybara/internal/store"
	"capybara/internal/traffic"
)

type router interface {
	dohRouter
	traffic.Source
	SetupTraffic(context.Context, string) error
	Authenticate(context.Context, string) ([32]byte, error)
	AccountVersion() ([32]byte, error)
	Status(context.Context) (openwrt.System, error)
	Hostname(context.Context) (openwrt.HostnameState, error)
	SetHostname(context.Context, openwrt.HostnameState, string) error
	Reboot(context.Context) error
	BootInfo(context.Context) (openwrt.BootInfo, error)
	Timezones(context.Context) (openwrt.Timezones, error)
	SetTimezone(context.Context, string, string) error
	RecoverTimezone(context.Context) error
	Devices(context.Context) ([]openwrt.Device, error)
	WatchDeviceEvents(context.Context, func(openwrt.DeviceEvent))
	DeviceInventory(context.Context) (openwrt.DeviceInventory, error)
	DeviceBlocks(context.Context) ([]openwrt.DeviceBlock, error)
	SetDeviceBlocked(context.Context, openwrt.DeviceBlock, bool, bool) ([]openwrt.DeviceBlock, error)
	DeviceHostname(context.Context, string) (openwrt.DeviceHostnameState, error)
	SetDeviceHostname(context.Context, string, string, string) (openwrt.DeviceHostnameState, error)
	RecoverDeviceHostname(context.Context) error
	DeviceIP(context.Context, string) (openwrt.DeviceIPState, error)
	SetDeviceIP(context.Context, string, string, string) (openwrt.DeviceIPState, error)
	RecoverDeviceIP(context.Context) error
	DeviceLimits(context.Context) (openwrt.LimitConfig, error)
	RefreshDeviceLimits(context.Context) error
	SetDeviceLimit(context.Context, openwrt.DeviceLimit, openwrt.DeviceLimit) error
	WiFi(context.Context) (openwrt.WiFiConfig, error)
	WiFiHealth(context.Context, openwrt.WiFiHealthTarget) (openwrt.WiFiHealth, error)
	AddWiFi(context.Context, openwrt.WiFiInput) error
	EditWiFi(context.Context, openwrt.WiFiRef, string, string) error
	UpdateWiFi(context.Context, openwrt.WiFiRef, openwrt.WiFiUpdate) error
	SetWiFiRadio(context.Context, openwrt.WiFiRadioInput) error
	SetWiFiAccess(context.Context, openwrt.WiFiRef, bool, *bool, *bool, *openwrt.WiFiAccessSnapshot) error
	SetWiFiBands(context.Context, openwrt.WiFiRef, []string) error
	SetWiFiEnabled(context.Context, openwrt.WiFiRef, bool) error
	DeleteWiFi(context.Context, openwrt.WiFiRef) error
	Hosts(context.Context) ([]openwrt.Host, error)
	SetHosts(context.Context, string, []openwrt.Host) error
}

type api struct {
	dns                  *dnsconfig.Manager
	dnsStats             dnsstats.Collector
	dnsTask              dnsTask
	dnsBlocked           atomic.Bool
	dohTask              dohTask
	dohBlocked           atomic.Bool
	testingDoH           atomic.Bool
	proxy                proxyManager
	proxyReads           proxyTrafficReads
	proxyTask            proxyTask
	dav                  *rulesync.Manager
	davTasks             syncTasks
	davBlocked           atomic.Bool
	proxyBlocked         atomic.Bool
	tasksBlocked         atomic.Bool
	statusHistoryBlocked atomic.Bool
	logs                 *diagnostics.Service
	readLogs             logReader
	reading              chan struct{}
	repeats              repeats
	http.Handler
	runtime           Runtime
	updates           updateTask
	firmware          firmwareTask
	packages          sync.Mutex
	traffic           traffic.History
	history           deviceHistory
	wifiFaults        wifiFaultLog
	checkingWiFi      atomic.Bool
	recovery          recoveryQueue
	rebootPending     atomic.Bool
	rebootBlocked     atomic.Bool
	updateBlocked     atomic.Bool
	migrationIssue    atomic.Pointer[openwrt.MigrationIssue]
	deviceNameBlocked atomic.Bool
	deviceIPBlocked   atomic.Bool
	cleanupBlocked    atomic.Bool
	zonePending       atomic.Uint64
	limitPending      atomic.Uint64
	setup             trafficTask
	router            router
	db                *store.Store
	state             state
	manual            rebootGuard
	activity          sync.RWMutex
}

type Handler interface {
	http.Handler
	WaitForSetup()
	AdoptSystemConfig(context.Context)
	StartDeviceHistory(context.Context) func()
}

func New(client router, web fs.FS, db *store.Store) Handler {
	return NewWithRuntime(client, web, db, Runtime{Port: func() int { return store.DefaultPort }})
}

func NewWithRuntime(client router, web fs.FS, db *store.Store, rt Runtime) Handler {
	manager := proxy.New()
	if device, ok := client.(*openwrt.Client); ok {
		manager.BindDoH(device)
	}
	a := &api{
		runtime: rt, proxy: manager,
		traffic: traffic.History{Resets: db},
		router:  client, db: db, state: state{attempts: make(map[string][]time.Time)},
		logs: diagnostics.Default, readLogs: diagnostics.Read, reading: make(chan struct{}, 2),
	}
	if device, ok := client.(rulesync.Device); ok {
		a.dav = rulesync.New("/", device, manager)
		if store, ok := rt.Tasks.(rulesync.TaskStore); ok {
			a.dav.BindTasks(store)
		}
		if native, ok := client.(*openwrt.Client); ok {
			a.dns = dnsconfig.New(dnsconfig.Root, native, manager, platform.Apply)
			manager.BindDNSRules(a.dns.UsesOutlet)
			a.dns.BindLookup(dnsruntime.Explain)
			a.dnsStats = dnsstats.Collector{Dir: dnsstats.RunDir, Rules: dnsruntime.Stats, DoH: native.SampleDoH}
			a.dav.BindDNS(a.dns)
		}
	}
	a.updates.init(rt)
	a.traffic.BeginResetRecovery = func() func() { return a.beginActivity(nil, exclusiveChange) }
	mux := http.NewServeMux()
	origin := http.NewCrossOriginProtection()
	mux.Handle(sessionPath, origin.Handler(http.HandlerFunc(a.handle)))
	mux.Handle(sessionPath+"/logs", origin.Handler(a.setting(a.logsPage)))
	mux.Handle(sessionPath+"/hostname", origin.Handler(a.setting(a.hostname)))
	mux.Handle(sessionPath+"/reboot", origin.Handler(http.HandlerFunc(a.reboot)))
	for _, suffix := range []string{"", "/save", "/delete", "/run", "/reboot", "/detail", "/history", "/output", "/repair", "/preview"} {
		mux.Handle(tasksPath+suffix, origin.Handler(http.HandlerFunc(a.taskRequest)))
	}
	mux.Handle(taskBackupPath, origin.Handler(http.HandlerFunc(a.syncRequest)))
	mux.Handle(taskRemotePath, origin.Handler(http.HandlerFunc(a.taskRemote)))
	mux.Handle(taskRestorePath, origin.Handler(http.HandlerFunc(a.taskRemote)))
	mux.Handle(sessionPath+"/power-history", origin.Handler(http.HandlerFunc(a.powerHistory)))
	mux.Handle(sessionPath+"/status-history", origin.Handler(http.HandlerFunc(a.statusHistory)))
	mux.Handle(sessionPath+"/timezone", origin.Handler(a.setting(a.timezone)))
	mux.Handle(sessionPath+"/hosts", origin.Handler(a.setting(a.hosts)))
	mux.Handle(dnsStatsPath, origin.Handler(http.HandlerFunc(a.dnsStatsRequest)))
	mux.Handle(dnsPath, origin.Handler(http.HandlerFunc(a.dnsRequest)))
	mux.Handle(dnsPath+"/lookup", origin.Handler(http.HandlerFunc(a.dnsLookup)))
	mux.Handle(feedSyncPath, origin.Handler(http.HandlerFunc(a.syncRequest)))
	mux.Handle(dohPath, origin.Handler(http.HandlerFunc(a.dohStatus)))
	mux.Handle(dohPath+"/setup", origin.Handler(http.HandlerFunc(a.dohSetup)))
	mux.Handle(dohPath+"/test", origin.Handler(http.HandlerFunc(a.dohTest)))
	mux.Handle(webdavPath, origin.Handler(http.HandlerFunc(a.webdavSettings)))
	mux.Handle(rulesSyncPath, origin.Handler(http.HandlerFunc(a.syncRequest)))
	mux.Handle(outletsSyncPath, origin.Handler(http.HandlerFunc(a.syncRequest)))
	mux.Handle(hostsSyncPath, origin.Handler(http.HandlerFunc(a.syncRequest)))
	mux.Handle(proxyPath, origin.Handler(http.HandlerFunc(a.proxyRequest)))
	mux.Handle(sessionPath+"/proxy-traffic", origin.Handler(http.HandlerFunc(a.proxyTraffic)))
	mux.Handle(proxyPath+"/upload", origin.Handler(http.HandlerFunc(a.proxyUpload)))
	mux.Handle(sessionPath+"/devices", origin.Handler(http.HandlerFunc(a.devices)))
	mux.Handle(sessionPath+"/device-rates", origin.Handler(http.HandlerFunc(a.deviceRates)))
	mux.Handle(sessionPath+"/device-forget", origin.Handler(a.setting(a.forgetDevice)))
	mux.Handle(sessionPath+"/device-blocks", origin.Handler(a.deviceSetting(a.deviceBlocks)))
	mux.Handle(sessionPath+"/device-alias", origin.Handler(a.deviceSetting(a.deviceAlias)))
	mux.Handle(sessionPath+"/device-hostname", origin.Handler(a.deviceSetting(a.deviceHostname)))
	mux.Handle(sessionPath+"/device-ip", origin.Handler(a.deviceSetting(a.deviceIP)))
	mux.Handle(sessionPath+"/device-limits", origin.Handler(a.deviceSetting(a.deviceLimits)))
	mux.Handle(sessionPath+"/wifi", origin.Handler(a.setting(a.wifi)))
	mux.Handle(sessionPath+"/wifi-health", origin.Handler(http.HandlerFunc(a.wifiHealth)))
	mux.Handle(sessionPath+"/wifi-radio", origin.Handler(a.setting(a.wifiRadio)))
	mux.Handle(sessionPath+"/device-traffic", origin.Handler(http.HandlerFunc(a.deviceTraffic)))
	mux.Handle(sessionPath+"/traffic-reset", origin.Handler(http.HandlerFunc(a.trafficReset)))
	mux.Handle(sessionPath+"/speed", origin.Handler(a.speed()))
	mux.Handle(sessionPath+"/traffic-setup", origin.Handler(http.HandlerFunc(a.trafficSetup)))
	mux.Handle(archivePath, origin.Handler(http.HandlerFunc(a.trafficSetup)))
	mux.Handle(sessionPath+"/settings", origin.Handler(http.HandlerFunc(a.settings)))
	mux.Handle(sessionPath+"/recovery", origin.Handler(http.HandlerFunc(a.systemRecovery)))
	mux.Handle(sessionPath+"/update", origin.Handler(http.HandlerFunc(a.serviceUpdate)))
	mux.Handle(sessionPath+"/firmware", origin.Handler(http.HandlerFunc(a.firmwareUpdate)))
	mux.HandleFunc("/api/", http.NotFound)
	files := http.FileServerFS(web)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		files.ServeHTTP(w, r)
	})
	a.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			a.observe(w, r, mux)
			return
		}
		mux.ServeHTTP(w, r)
	})
	return a
}
