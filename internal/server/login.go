package server

import (
	"net"
	"net/http"
	"time"
)

func (a *api) login(w http.ResponseWriter, r *http.Request, old string) {
	password, ok := readField(w, r, "password", 4096)
	if !ok {
		return
	}
	// 只信任直接连接地址, 按来源限制口令校验次数.
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if !a.state.allow(ip, time.Now()) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	version, err := a.router.Authenticate(r.Context(), password)
	if err != nil {
		failure(w, err)
		return
	}
	a.state.clear(ip)
	info, err := a.router.Status(r.Context())
	if err != nil {
		failure(w, err)
		return
	}
	// 事务提交后才签发 Cookie. 浏览器和数据库使用同一次读取的有效期.
	id, ttl, err := a.db.Create(r.Context(), old, version)
	if err != nil {
		failure(w, err)
		return
	}
	cookie(w, r, id, int(ttl.Seconds()))
	a.respond(w, r, info)
}
