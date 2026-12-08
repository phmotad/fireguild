package store

import (
	"context"
	"time"

	"github.com/phmotad/fireguild/internal/tenant"
)

// QueueDepth is how much waits in one of the hub's queues, for metrics.
type QueueDepth struct {
	Queue string // git_deliveries or embeddings
	Org   string
	State string // pending or failed; embeddings are always pending
	N     int
}

// Queues counts what waits in the background queues of every
// organization: git webhook deliveries and memory chunks without an
// embedding. It answers within two seconds or not at all.
func (s *Store) Queues() ([]QueueDepth, error) {
	ctx, cancel := context.WithTimeout(tenant.All(context.Background(), tenant.Instance), 2*time.Second)
	defer cancel()
	d := s.all(tenant.Instance)
	rows, err := d.QueryContext(ctx, `SELECT 'git_deliveries', org, status, count(*) FROM git_deliveries WHERE status IN ('pending','failed') GROUP BY org, status
		UNION ALL SELECT 'embeddings', org, 'pending', count(*) FROM memory_chunks WHERE embedding IS NULL GROUP BY org`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QueueDepth
	for rows.Next() {
		var q QueueDepth
		if err := rows.Scan(&q.Queue, &q.Org, &q.State, &q.N); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// Ready says whether the database answers, for /readyz.
func (s *Store) Ready(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return s.db.DB.PingContext(ctx)
}
