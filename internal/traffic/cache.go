package traffic

import "time"

const idleTimeout = time.Minute

// 只在访问时延长截止时间. 同一实例始终共用一个计时器, 空闲时主动释放所有设备的历史.
func (h *History) touchLocked() {
	h.idleAt = time.Now().Add(idleTimeout)
	if h.idle == nil {
		h.idle = time.AfterFunc(idleTimeout, h.expire)
	}
}

func (h *History) expire() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.idle == nil {
		return
	}
	// 到期回调和新请求可能同时等待锁. 以最近一次请求设置的截止时间为准.
	if left := time.Until(h.idleAt); left > 0 {
		h.idle.Reset(left)
		return
	}
	h.clearLocked()
}

func (h *History) clearLocked() {
	if h.idle != nil {
		h.idle.Stop()
		h.idle = nil
	}
	h.current = nil
	h.rates = rateSample{}
	h.meterRates = meterRates{}
	h.cache = nil
	h.storage.next = time.Time{}
	if h.cancel != nil {
		h.cancel()
	}
}

func (h *History) Invalidate() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clearLocked()
	h.storage = storageMonitor{}
}

// 关闭服务或在线更新时回收最后一个后台查询, 防止旧进程继续访问 nlbwmon.
func (h *History) Stop() {
	h.mu.Lock()
	h.closed = true
	done := h.done
	h.clearLocked()
	h.mu.Unlock()
	if done != nil {
		<-done
	}
}
