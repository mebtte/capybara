package server

import (
	"bytes"
	"encoding/json"

	"capybara/internal/doh"
)

const dohInputLimit = 32 << 10

type dohConfig doh.Config
type dohProviders []doh.Provider

// 保存与测试共享严格的服务商字段校验. 把 JSON 中的显式 false 和缺失的回退设置分开.
func (c *dohConfig) UnmarshalJSON(raw []byte) error {
	var enabled, fallback *bool
	dec := json.NewDecoder(bytes.NewReader(raw))
	if !decodeFields(dec, map[string]any{
		"enabled": &enabled, "fallback": &fallback, "strategy": &c.Strategy, "providers": (*dohProviders)(&c.Providers),
	}) || enabled == nil || fallback == nil {
		return doh.ErrInvalid
	}
	c.Enabled, c.Fallback = *enabled, *fallback
	return nil
}

func (list *dohProviders) UnmarshalJSON(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if head, err := dec.Token(); err != nil || head != json.Delim('[') {
		return doh.ErrInvalid
	}
	*list = dohProviders{}
	for dec.More() {
		var p doh.Provider
		if !decodeFields(dec, map[string]any{
			"name": (*wifiText)(&p.Name), "url": (*wifiText)(&p.URL), "bootstrap": &p.Bootstrap,
		}) || p.Bootstrap == nil {
			return doh.ErrInvalid
		}
		*list = append(*list, p)
	}
	if tail, err := dec.Token(); err != nil || tail != json.Delim(']') {
		return doh.ErrInvalid
	}
	return nil
}
