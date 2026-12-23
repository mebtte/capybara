package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"capybara/internal/openwrt"
)

// 新增接口兼容原来的单个 ID, 数组按顺序映射为主频段和第二频段.
type wifiRadios []string

func (ids *wifiRadios) UnmarshalJSON(data []byte) error {
	var radios []string
	if len(data) > 0 && data[0] == '"' {
		var id string
		if err := json.Unmarshal(data, &id); err != nil {
			return err
		}
		radios = []string{id}
	} else if err := json.Unmarshal(data, &radios); err != nil {
		return err
	}
	if !openwrt.ValidWiFiBands(radios) {
		return openwrt.ErrInvalidWiFi
	}
	*ids = radios
	return nil
}

func (a *api) wifi(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		w.Header().Set("Allow", "GET, POST, PUT, PATCH, DELETE")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	a.serveWiFi(w, r, a.writeWiFi)
}

// 网卡和热点共用同源校验, 写入超时和最新配置回读.
func (a *api) serveWiFi(w http.ResponseWriter, r *http.Request, write func(http.ResponseWriter, *http.Request) bool) {
	if !sameOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && !allowWrite(w, r) {
		return
	}
	if !a.authorized(w, r, sessionID(r)) {
		return
	}
	if r.Method != http.MethodGet {
		// 访问权限切换可能触发无线网络和防火墙重载, 为结果校验预留时间.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(90 * time.Second))
		if !write(w, r) {
			return
		}
	}

	// 各方法统一读取仅含公开字段的最新状态, 密码仅用于新增和编辑请求.
	sample := a.wifiFaults.started.Add(1)
	config, err := a.router.WiFi(r.Context())
	if err != nil {
		failure(w, err)
		return
	}
	a.wifiFaults.record(r.Context(), sample, config)
	if config.Radios == nil {
		config.Radios = []openwrt.WiFiRadio{}
	}
	if config.Networks == nil {
		config.Networks = []openwrt.WiFiNetwork{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(a.wifiResponse(r, config))
}

func (a *api) writeWiFi(w http.ResponseWriter, r *http.Request) bool {
	ctx := r.Context()
	var err error
	var internet *bool // 显式 false 表示仅内网, 缺失值和 null 均为无效请求.
	if r.Method == http.MethodPost {
		var input openwrt.WiFiInput
		var radios wifiRadios
		enabled := true // 旧版请求省略此字段时沿用新增即启用的行为.
		if !readObject(w, r, 2048, map[string]any{
			"radio": &radios, "ssid": (*wifiText)(&input.SSID),
			"encryption": &input.Encryption, "password": &optionalField{(*wifiText)(&input.Password)},
			"limit":    &optionalField{(*wifiLimit)(&input.Limit)},
			"enabled":  &optionalField{&enabled},
			"internet": &internet, "lan": &optionalField{&input.LAN}, "admin": &optionalField{&input.Admin},
		}) {
			return false
		}
		input.Radio, input.Disabled = radios[0], !enabled
		if len(radios) == 2 {
			input.Secondary = radios[1]
		}
		if internet == nil || !openwrt.ValidWiFiInput(input) {
			w.WriteHeader(http.StatusBadRequest)
			return false
		}
		input.Internet = *internet
		err = a.router.AddWiFi(ctx, input)
	} else {
		// 编辑和删除共用弹窗中的原始网卡集合, 与用户选择的目标频段分开解析.
		var ref openwrt.WiFiRef
		var expectedRadios []string
		var patch wifiPatch
		// 更新时省略字段表示保留各自的权限, 明确传入 false 才关闭.
		var lan, admin *bool
		var expected *wifiAccessSnapshot
		fields := map[string]any{
			"id": &ref.ID, "radio": &ref.Radio, "ssid": (*wifiText)(&ref.SSID),
			"expectedRadios": &expectedRadios, "revision": &ref.Revision,
		}
		switch r.Method {
		case http.MethodPut:
			fields["internet"] = &internet
			fields["lan"] = &optionalField{&lan}
			fields["admin"] = &optionalField{&admin}
			fields["expectedAccess"] = &optionalField{&expected}
		case http.MethodPatch:
			patch.addFields(fields)
		}
		if !readObject(w, r, 2048, fields) {
			return false
		}
		if !openwrt.ValidRevision(ref.Revision) || !openwrt.ValidWiFiBands(expectedRadios) || !slices.Contains(expectedRadios, ref.Radio) {
			w.WriteHeader(http.StatusBadRequest)
			return false
		}
		// 主网卡由原接口指定, 允许双频数组以任意顺序提交.
		for _, id := range expectedRadios {
			if id != ref.Radio {
				ref.Secondary = id
			}
		}
		switch {
		case !openwrt.ValidWiFiRef(ref):
			err = openwrt.ErrInvalidWiFi
		case r.Method == http.MethodPut && internet != nil:
			err = a.router.SetWiFiAccess(ctx, ref, *internet, lan, admin, (*openwrt.WiFiAccessSnapshot)(expected))
		case r.Method == http.MethodPatch:
			switch {
			case patch.update != nil || patch.newSSID != nil || patch.password != nil:
				setAction(w, "wifi.edit")
			case patch.enabled != nil && *patch.enabled:
				setAction(w, "wifi.enable")
			case patch.enabled != nil:
				setAction(w, "wifi.disable")
			case patch.radios != nil:
				setAction(w, "wifi.bands")
			}
			err = patch.apply(ctx, a.router, ref)
		case r.Method == http.MethodDelete:
			err = a.router.DeleteWiFi(ctx, ref)
		default:
			err = openwrt.ErrInvalidWiFi
		}
	}
	return a.wifiWriteOK(w, err)
}

// 热点, 网卡和黑名单共用恢复流程. 成功写入或遇到冲突时也可能留下待清理的记录.
func (a *api) trackWiFiRecovery(err error) {
	if errors.Is(err, openwrt.ErrWiFiEditPending) || errors.Is(err, openwrt.ErrWiFiRollback) {
		a.scheduleWiFiRecovery()
	} else if a.runtime.WiFiRecoveryStatus != nil {
		a.checkWiFiRecovery()
	}
}

func (a *api) wifiWriteOK(w http.ResponseWriter, err error) bool {
	a.trackWiFiRecovery(err)
	return wifiResultOK(w, err)
}

func wifiResultOK(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, openwrt.ErrInvalidWiFi):
		w.WriteHeader(http.StatusBadRequest)
	case errors.Is(err, openwrt.ErrWiFiSharedLAN):
		w.WriteHeader(http.StatusUnprocessableEntity)
	case errors.Is(err, openwrt.ErrWiFiEditPending):
		w.WriteHeader(http.StatusFailedDependency)
	case errors.Is(err, openwrt.ErrWiFiRollback):
		w.WriteHeader(http.StatusInternalServerError)
	case errors.Is(err, openwrt.ErrWiFiEditRecovered):
		w.Header().Set("X-Capybara-WiFi-Recovered", "1")
		w.WriteHeader(http.StatusConflict)
	case errors.Is(err, openwrt.ErrWiFiConflict):
		w.WriteHeader(http.StatusConflict)
	default:
		failure(w, err)
	}
	return false
}
