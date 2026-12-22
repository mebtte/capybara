package proxy

import "strings"

const defaultUpdateHours = 24

func validUpdateHours(hours int) bool {
	return hours == 0 || hours == 1 || hours == 12 || hours == 24
}

// 旧配置只保存自动更新开关. 开启时按原来的每日更新处理, 关闭时保留手动更新.
func (s Subscription) hours() int {
	if s.AutoUpdate && s.UpdateHours == 0 {
		return defaultUpdateHours
	}
	return s.UpdateHours
}

// 只改名称或周期时沿用原地址和凭据. 旧客户端提交开关时保留已有的自动更新周期.
func (c Config) editedSubscription(q Command, index int) (Subscription, error) {
	s := Subscription{ID: q.ID, Name: q.Name, URL: strings.TrimSpace(q.URL), UpdateHours: defaultUpdateHours}
	if index >= 0 {
		original := c.Subscriptions[index]
		s.UpdateHours = original.hours()
		if s.URL == "" {
			s.URL = original.URL
		}
	}
	if q.UpdateHours != nil {
		if !validUpdateHours(*q.UpdateHours) || q.AutoUpdate != nil {
			return Subscription{}, ErrInvalid
		}
		s.UpdateHours = *q.UpdateHours
	} else if q.AutoUpdate != nil {
		if !*q.AutoUpdate {
			s.UpdateHours = 0
		} else if s.UpdateHours == 0 {
			s.UpdateHours = defaultUpdateHours
		}
	}
	s.AutoUpdate = s.UpdateHours > 0
	if _, err := parseSubscriptionURL(s.URL); err != nil {
		return Subscription{}, err
	}
	return s, nil
}
