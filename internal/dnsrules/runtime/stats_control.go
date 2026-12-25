package runtime

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"time"

	"capybara/internal/dnsstats/model"
)

func (s *Service) writeStats(c net.Conn) {
	c.SetWriteDeadline(time.Now().Add(time.Second))
	json.NewEncoder(c).Encode(s.stats.snapshot(time.Now()))
}

func readStats(ctx context.Context, path string) (model.Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return model.Snapshot{}, os.ErrNotExist
	}
	var snapshot model.Snapshot
	if err := exchange(ctx, path, []byte{0, 0, statsQuery}, &snapshot, 2<<20, false); err != nil || snapshot.StartedAt <= 0 || len(snapshot.Minutes) == 0 || len(snapshot.Minutes) > 6 {
		if ctx.Err() != nil {
			return model.Snapshot{}, ctx.Err()
		}
		return model.Snapshot{}, unavailable
	}
	return snapshot, nil
}

// Stats 供面板与 cron 读取同一份累积快照. 每分钟内可安全重复读取.
func Stats(ctx context.Context) (model.Snapshot, error) {
	return readStats(ctx, Dir+"/"+Socket)
}
