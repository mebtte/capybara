package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/user"
	"strconv"
	"time"

	"capybara/internal/openwrt"
	"capybara/internal/store"
	"capybara/internal/traffic"
)

const (
	cookieName  = "capybara_session"
	sessionPath = "/api/session"
)

func cookie(w http.ResponseWriter, r *http.Request, id string, age int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: id, Path: sessionPath, HttpOnly: true,
		MaxAge: age, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil})
}

type runtimeUser struct {
	UID  int    `json:"uid"`
	Name string `json:"name,omitempty"`
}

// 登录账号和服务进程的有效用户分别展示. 系统账号查询失败时保留有效 UID.
func currentRuntimeUser(lookup func(string) (*user.User, error)) runtimeUser {
	current := runtimeUser{UID: os.Geteuid()}
	if account, err := lookup(strconv.Itoa(current.UID)); err == nil {
		current.Name = account.Username
	}
	return current
}

func (a *api) respond(w http.ResponseWriter, req *http.Request, info openwrt.System) {
	// 用本次状态的接口计数预览自然日增量, 刷新页面只读. 统计故障隔离在单张卡片内.
	var wan *trafficResponse
	if a.runtime.SampleTraffic != nil {
		ctx, cancel := context.WithTimeout(req.Context(), time.Second)
		defer cancel()
		if now, err := a.router.LocalTime(ctx); err == nil {
			if report, err := traffic.WANReport(ctx, a.db, now, info.WAN); err == nil {
				wan = &trafficResponse{report, a.archiveIssue(req.Context())}
			}
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		User        string           `json:"user"`
		RuntimeUser runtimeUser      `json:"runtimeUser"`
		System      openwrt.System   `json:"system"`
		WAN         *trafficResponse `json:"wanTraffic,omitempty"`
	}{"root", currentRuntimeUser(user.LookupId), info, wan})
}

func failure(w http.ResponseWriter, err error) {
	if errors.Is(err, openwrt.ErrUnauthorized) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.WriteHeader(http.StatusServiceUnavailable)
}

func sessionID(r *http.Request) string {
	if c, err := r.Cookie(cookieName); err == nil {
		return c.Value
	}
	return ""
}

func (a *api) handle(w http.ResponseWriter, r *http.Request) {
	if (r.Method == http.MethodPost || r.Method == http.MethodDelete) && !allowWrite(w, r) {
		return
	}
	id := sessionID(r)
	switch r.Method {
	case http.MethodPost:
		a.login(w, r, id)
	case http.MethodGet:
		if a.authorized(w, r, id) {
			a.status(w, r)
		}
	case http.MethodDelete:
		if err := a.db.Revoke(r.Context(), id); err != nil {
			failure(w, err)
			return
		}
		cookie(w, r, "", -1)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// 读取和写入都要核对持久会话及当前 root 账号的凭据版本.
func (a *api) authorized(w http.ResponseWriter, r *http.Request, id string) bool {
	if id == "" {
		w.WriteHeader(http.StatusUnauthorized)
		return false
	}
	version, err := a.router.AccountVersion()
	if err != nil {
		a.rejectAccount(w, r, id, err)
		return false
	}
	ttl, err := a.db.Access(r.Context(), id, version)
	// 写锁等待期间 root 凭据可能改变. 复核通过后允许查询, 沿用原 Cookie 的到期时间.
	if err == store.ErrSessionRenewal && r.Method == http.MethodGet {
		current, err := a.router.AccountVersion()
		if err == nil && current != version {
			err = openwrt.ErrUnauthorized
		}
		if err != nil {
			a.rejectAccount(w, r, id, err)
			return false
		}
		return true
	}
	if err != nil {
		failure(w, err)
		return false
	}
	if ttl == 0 {
		cookie(w, r, "", -1)
		w.WriteHeader(http.StatusUnauthorized)
		return false
	}
	// 沿用本次验证的会话, 浏览器与路由器都从最后一次访问重新计算闲置时长.
	cookie(w, r, id, int(ttl.Seconds()))
	return true
}

func (a *api) rejectAccount(w http.ResponseWriter, r *http.Request, id string, err error) {
	if errors.Is(err, openwrt.ErrUnauthorized) {
		if e := a.db.Revoke(r.Context(), id); e != nil {
			failure(w, e)
			return
		}
		cookie(w, r, "", -1)
	}
	failure(w, err)
}

func (a *api) status(w http.ResponseWriter, r *http.Request) {
	info, err := a.router.Status(r.Context())
	if err != nil {
		failure(w, err)
		return
	}
	a.respond(w, r, info)
}
