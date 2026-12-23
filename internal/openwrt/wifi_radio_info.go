package openwrt

import (
	"slices"
	"strconv"
	"strings"
)

// 只将公开字段传给 HTTP 层. Before 仅在写入前的预检中存在, 用于检测其它进程的改动.
type wifiSnapshot struct {
	WiFiConfig
	Identities map[string]wifiTrafficIdentity       `json:"identities"`
	Runtime    map[string]map[string]wifiBandSample `json:"runtime"`
	Details    map[string]radioDetail               `json:"details"`
	Before     string                               `json:"before"`
}

type radioDetail struct {
	Channel, HTMode, TXPower, Country string
	HTModes                           []string
	Frequencies                       []radioFrequency
	Powers                            []int
	CurrentChannel, CurrentPower      *int
	CurrentMode                       string
}

type radioFrequency struct {
	Channel, MHz int
	Restricted   bool
	Flags        []string
}

func (raw wifiSnapshot) config() WiFiConfig {
	for i := range raw.Radios {
		r := &raw.Radios[i]
		d, found := raw.Details[r.ID]
		if !found || (r.Band != "2g" && r.Band != "5g") || !validRadioFields(d.Channel, d.HTMode, d.TXPower) {
			continue
		}
		s := &WiFiRadioSettings{
			Channel: d.Channel, HTMode: d.HTMode, TXPower: d.TXPower,
			Channels: []int{}, DFS: []int{}, HTModes: []string{}, Powers: []int{}, SSIDs: []string{},
		}
		for _, n := range raw.Networks {
			if n.Radio == r.ID || n.Secondary == r.ID {
				s.SSIDs = append(s.SSIDs, n.SSID)
			}
		}
		for _, f := range d.Frequencies {
			if !f.usable(r.Band) || slices.Contains(s.Channels, f.Channel) {
				continue
			}
			s.Channels = append(s.Channels, f.Channel)
			if r.Band == "5g" && (f.Channel >= 52 && f.Channel <= 144 || slices.Contains(f.Flags, "radar")) {
				s.DFS = append(s.DFS, f.Channel)
			}
		}
		for _, m := range d.HTModes {
			if supportedMode(r.Band, m) && !slices.Contains(s.HTModes, m) {
				s.HTModes = append(s.HTModes, m)
			}
		}
		for _, p := range d.Powers {
			if p >= 0 && p <= 60 && !slices.Contains(s.Powers, p) {
				s.Powers = append(s.Powers, p)
			}
		}
		slices.Sort(s.Channels)
		slices.Sort(s.DFS)
		slices.Sort(s.Powers)
		if !r.Disabled {
			if c := d.CurrentChannel; c != nil && *c > 0 && *c <= 196 {
				s.CurrentChannel = c
			}
			if p := d.CurrentPower; p != nil && *p >= 0 && *p <= 60 {
				s.CurrentPower = p
			}
			if w := modeWidth(d.CurrentMode); w != 0 {
				s.CurrentWidth = &w
			}
		}
		r.Settings = s
		s.Revision = r.revision(d.Country)
	}
	return raw.WiFiConfig
}

func modeWidth(mode string) int {
	if mode == "NOHT" {
		return 20
	}
	if !radioMode.MatchString(mode) {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimRight(strings.TrimLeft(mode, "VHTE"), "+-"))
	return n
}

func supportedMode(band, mode string) bool {
	switch mode {
	case "NOHT", "HT20", "HT40", "HE20", "HE40":
		return true
	case "VHT20", "VHT40", "VHT80", "VHT160", "HE80", "HE160":
		return band == "5g"
	}
	return false
}

func (f radioFrequency) usable(band string) bool {
	if f.Restricted || slices.Contains(f.Flags, "no_ir") || slices.Contains(f.Flags, "no_20mhz") {
		return false
	}
	if band == "2g" {
		return f.Channel >= 1 && f.Channel <= 14 && f.MHz >= 2400 && f.MHz < 2500
	}
	return f.Channel >= 36 && f.Channel <= 177 && f.MHz >= 5000 && f.MHz < 5925
}

// 宽信道由多条连续的 20 MHz 子信道构成. 逐条核对本机驱动在当前监管域上报的限制.
func supportsWidth(band, mode string, ch int, freqs []radioFrequency) bool {
	w := modeWidth(mode)
	ok := func(n int, limit string) bool {
		for _, f := range freqs {
			if f.Channel == n && f.usable(band) {
				return !(strings.HasPrefix(mode, "HE") && slices.Contains(f.Flags, "no_he")) &&
					(limit == "" || !slices.Contains(f.Flags, limit))
			}
		}
		return false
	}
	if !ok(ch, "") {
		return false
	}
	if band == "2g" {
		if ch == 14 {
			return mode == "NOHT"
		}
		if w <= 20 {
			return true
		}
		return w == 40 && ((ch <= 9 && ok(ch, "no_ht40+") && ok(ch+4, "no_ht40-")) ||
			(ch >= 5 && ok(ch, "no_ht40-") && ok(ch-4, "no_ht40+")))
	}
	if w <= 20 {
		return true
	}
	base := 36
	if ch >= 149 {
		base = 149
	} else if ch >= 100 {
		base = 100
	}
	if (ch-base)%4 != 0 {
		return false
	}
	start := base + (ch-base)/(w/5)*(w/5)
	for n := start; n < start+w/5; n += 4 {
		limit := "no_" + strconv.Itoa(w) + "mhz"
		if w == 40 {
			limit = "no_ht40+"
			if n > start {
				limit = "no_ht40-"
			}
		}
		if !ok(n, limit) {
			return false
		}
	}
	return true
}
