package worker

import (
	"context"
	"log"
	"time"

	"github.com/dstryaaa/nhtk-sp5/internal/repo"
)

// RunReaper блокируется, пока ctx не отменён. Каждый interval чистит stale Running.
func RunReaper(ctx context.Context, r *repo.Repo, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n, err := r.RequeueStale(ctx)
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("reaper: %v", err)
				}
				continue
			}
			if n > 0 {
				log.Printf("reaper: вернул в очередь %d задач(и)", n)
			}
		}
	}
}
