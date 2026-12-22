package proxy

// 整个订阅占一个成员位置, 随订阅更新展开. 每个来源可选整个订阅或逐个选取节点.
func (c Config) checkMembers(members []Member) error {
	if len(members) > 256 {
		return ErrInvalid
	}
	seen := make(map[Member]bool, len(members))
	whole := map[string]bool{}
	for _, m := range members {
		if all, ok := whole[m.Subscription]; !ok {
			if c.subscription(m.Subscription) < 0 {
				return ErrChanged
			}
			whole[m.Subscription] = m.All
		} else if all || m.All {
			return ErrInvalid
		}
		if seen[m] || m.All && m.Node != "" || !m.All && !validText(m.Node, 256) {
			return ErrInvalid
		}
		seen[m] = true
	}
	return nil
}
