// Package dnsstats 汇总 DNS 两个独立服务的计数, cron 采样与页面只读预览共用算法.
package dnsstats

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"capybara/internal/dnsstats/model"
	"capybara/internal/rebootlock"
	"capybara/internal/store"
	"capybara/internal/tasks"
)

const RunDir = "/var/run/capybara-dns-stats"
const fileName = "pending"

type SampleFunc func(context.Context, time.Time, model.DoHState) (model.DoHState, []model.Minute, error)
type SnapshotFunc func(context.Context) (model.Snapshot, error)
type ArchiveFunc func(context.Context, time.Time, []model.Minute) error

type Collector struct {
	Dir     string
	DoH     SampleFunc
	Rules   SnapshotFunc
	Archive ArchiveFunc
}

// 当前小时只写 tmpfs. Previous 保留最近几个分钟的服务累计值, 支持 cron 漏采和多次读取.
type pending struct {
	At       int64
	DoH      model.DoHState
	Instance int64
	Previous []model.Minute
	Minutes  map[int64]*model.Minute `json:"-"`
	Warning  string
}

func (p *pending) add(v model.Minute) {
	if p.Minutes[v.At] == nil {
		p.Minutes[v.At] = &model.Minute{At: v.At}
	}
	p.Minutes[v.At].Add(v)
}

func advance(current, last uint64) uint64 {
	if current < last {
		return current
	}
	return current - last
}

func difference(v, prev map[string]uint64) map[string]uint64 {
	if len(v) == 0 {
		return nil
	}
	out := map[string]uint64{}
	for key, n := range v {
		if delta := advance(n, prev[key]); delta != 0 {
			out[key] = delta
		}
	}
	return out
}

// 同一进程每分钟返回累计值. 重启后的初始值从零算起, 保留同一分钟内旧进程已采到的部分.
func (p *pending) overlay(s model.Snapshot, now int64) {
	prev := map[int64]model.Minute{}
	if p.Instance == s.StartedAt {
		for _, v := range p.Previous {
			prev[v.At] = v
		}
	}
	// 快照读取可能跨分钟, 下一次采样只扣除这次真正合并的值.
	p.Previous = nil
	for _, v := range s.Minutes {
		if v.At%60 != 0 || v.At > now || v.At < now-6*60 || !v.Rules {
			continue
		}
		last := prev[v.At]
		p.Previous = append(p.Previous, v)
		p.add(model.Minute{At: v.At, Rules: true,
			Queries: advance(v.Queries, last.Queries), Blocked: advance(v.Blocked, last.Blocked),
			Mapped: advance(v.Mapped, last.Mapped), Allowed: advance(v.Allowed, last.Allowed),
			Sources: difference(v.Sources, last.Sources), Hits: difference(v.Hits, last.Hits),
			SubscriptionHits: difference(v.SubscriptionHits, last.SubscriptionHits),
			Domains:          difference(v.Domains, last.Domains), Devices: difference(v.Devices, last.Devices)})
	}
	p.Instance = s.StartedAt
}

// 缓冲中保留跨整点的末几分钟, 避免服务还在报告上一小时的增量时提前封存.
func ArchiveCutoff(now time.Time) time.Time {
	return now.Add(-6 * time.Minute).Truncate(time.Hour)
}

func (p *pending) cutoff() int64 {
	return ArchiveCutoff(time.Unix(p.At, 0)).Unix()
}

func (c Collector) Collect(ctx context.Context, now time.Time) error {
	if err := privateDir(c.Dir); err != nil {
		return err
	}
	lock, err := rebootlock.Exclusive(filepath.Join(c.Dir, "lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	p, err := c.load()
	if err != nil {
		return err
	}
	sec := now.Unix()
	if sec < 946684800 {
		return nil
	}
	if p.At > sec {
		p = pending{Minutes: map[int64]*model.Minute{}}
	}
	p.At, p.Warning = sec, ""
	s, ruleErr := c.Rules(ctx)
	if ruleErr == nil {
		p.overlay(s, sec)
	} else if !errors.Is(ruleErr, os.ErrNotExist) {
		p.Warning = "读取域名规则统计失败"
	}
	cursor, rows, dohErr := c.DoH(ctx, now, p.DoH)
	if dohErr == nil {
		p.DoH = cursor
		for _, v := range rows {
			if v.At%60 == 0 && v.At <= sec && v.At >= sec-6*60 {
				p.add(v)
			}
		}
	} else {
		p.Warning = "读取 DoH 统计失败"
	}
	// 按整小时淘汰. 提交成功后若清理中断, 重试必须仍持有该小时的完整数据.
	var archive []model.Minute
	until := p.cutoff()
	for at, v := range p.Minutes {
		if at < (sec/3600-1)*3600 || at > sec {
			delete(p.Minutes, at)
			continue
		}
		if at < until {
			archive = append(archive, *v)
		}
	}
	if len(p.Minutes) == 0 && ruleErr != nil && p.DoH.At == 0 && p.Warning == "" {
		return c.clear()
	}
	// 原子记录游标和待归档数据, 再提交 SQLite. 两步之间中断后按时间桶幂等覆盖.
	if err := c.save(p); err != nil {
		return err
	}
	if len(archive) == 0 {
		return nil
	}
	if err := c.Archive(ctx, time.Unix(until, 0).In(now.Location()), archive); err != nil {
		return err
	}
	for _, v := range archive {
		delete(p.Minutes, v.At)
	}
	return c.save(p)
}

// 仅封存已结束的小时才打开数据库, 每分钟采样沿用内存文件系统.
func Archive(path string) ArchiveFunc {
	return func(ctx context.Context, until time.Time, rows []model.Minute) error {
		// 仅在每小时归档时读取 OpenWrt 的时区, 采样和重试仍以同一个 UTC 整点为界.
		if local, _, err := tasks.RouterTime(ctx); err == nil {
			until = until.In(local.Location())
		}
		db, err := store.Open(path)
		if err != nil {
			return err
		}
		defer db.Close()
		return db.ArchiveDNS(ctx, until, rows)
	}
}
