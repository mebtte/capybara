package openwrt

import (
	"strconv"

	"capybara/internal/rebootlock"
)

// 迁移前逐字核对正式版的重启命令. 持锁后以运行秒数检查和写入标记, 重启失败时立即清空.
var scheduledCommand = `/usr/bin/ucode -e '` +
	`let fs=require("fs"),p="` + rebootlock.Path + `",f=fs.open(p,"a",0600),reason=f?"busy":"unavailable"; ` +
	`if(f && f.lock("xn")){ ` +
	`let s=fs.readfile(p),t=int(s),u=fs.readfile("/proc/uptime"),v=u && split(u,".")[0],n=int(v); ` +
	`if(s==null || !u || !(n>=0)) reason="unavailable"; ` +
	`else if(s=="" || !(t>=0 && t<=n && n-t<` + strconv.Itoa(rebootlock.PendingSeconds) + `)){ ` +
	`if(fs.writefile(p,v)==length(v)){ let rc=system("/sbin/reboot"); if(rc!==0) fs.writefile(p,""); exit(rc); } ` +
	`reason="unavailable"; }} ` +
	`let log=fs.popen("/usr/bin/logger -p user.info -t \"capybara[$$]\"","w"); ` +
	`log.write({time:trim(fs.popen("/bin/date -u -Iseconds","r").read("all")),level:"WARN",` +
	`module:"reboot",action:"reboot.scheduled",result:"skipped",reason:reason}); log.close();'`
