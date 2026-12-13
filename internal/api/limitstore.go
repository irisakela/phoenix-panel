package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jmoiron/sqlx"
)

// LimitStore keeps rate limit and login attempt counters outside the
// process, so they survive restarts and are shared by every Phoenix
// instance that uses the same database.
type LimitStore interface {
	// Hit counts one hit in key's window, which starts with the first hit
	// and lasts period. The count never goes above max (0: no cap). It
	// returns the count after the hit and when the window ends.
	Hit(ctx context.Context, key string, period time.Duration, max int) (int, time.Time, error)
	// Peek returns the count of key's current window without counting.
	Peek(ctx context.Context, key string) (int, time.Time, error)
	// Clear forgets key.
	Clear(ctx context.Context, key string) error
}

// Limits is the store every RateLimiter and Attempts with a Name uses. When
// it is nil, or fails, counters are kept in memory.
var Limits LimitStore

// DBLimits stores counters in the phoenix_rate_limits table.
type DBLimits struct {
	DB  *sqlx.DB
	Log *slog.Logger

	lastCleanup atomic.Int64
	warned      sync.Once
}

// dbKey keeps keys within the column's length.
func dbKey(key string) string {
	if len(key) <= 191 {
		return key
	}
	sum := sha256.Sum256([]byte(key))
	return key[:120] + "#" + hex.EncodeToString(sum[:])
}

// Hit increments the counter in one statement. MySQL applies the SET
// clauses left to right, so both see the old reset_at.
func (s *DBLimits) Hit(ctx context.Context, key string, period time.Duration, max int) (int, time.Time, error) {
	s.cleanup(ctx)
	k := dbKey(key)
	us := period.Microseconds()
	capHits := max
	if capHits <= 0 {
		capHits = 1 << 30
	}
	_, err := s.DB.ExecContext(ctx, "INSERT INTO phoenix_rate_limits (`key`, hits, reset_at) VALUES (?, 1, NOW(6) + INTERVAL ? MICROSECOND) "+
		"ON DUPLICATE KEY UPDATE hits = IF(reset_at <= NOW(6), 1, LEAST(hits + 1, ?)), "+
		"reset_at = IF(reset_at <= NOW(6), NOW(6) + INTERVAL ? MICROSECOND, reset_at)", k, us, capHits, us)
	if err != nil {
		s.warn(err)
		return 0, time.Time{}, err
	}
	return s.Peek(ctx, key)
}

// Peek reads a counter; an expired one counts as zero.
func (s *DBLimits) Peek(ctx context.Context, key string) (int, time.Time, error) {
	var row struct {
		Hits int     `db:"hits"`
		Left float64 `db:"left_s"`
	}
	err := s.DB.GetContext(ctx, &row, "SELECT hits, TIMESTAMPDIFF(MICROSECOND, NOW(6), reset_at) / 1e6 AS left_s FROM phoenix_rate_limits WHERE `key` = ? AND reset_at > NOW(6)", dbKey(key))
	if err != nil {
		if isNoRows(err) {
			return 0, time.Time{}, nil
		}
		s.warn(err)
		return 0, time.Time{}, err
	}
	return row.Hits, time.Now().Add(time.Duration(row.Left * float64(time.Second))), nil
}

// Clear deletes a counter.
func (s *DBLimits) Clear(ctx context.Context, key string) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM phoenix_rate_limits WHERE `key` = ?", dbKey(key))
	return err
}

// cleanup removes expired rows at most every five minutes.
func (s *DBLimits) cleanup(ctx context.Context) {
	now := time.Now().Unix()
	last := s.lastCleanup.Load()
	if now-last < 300 || !s.lastCleanup.CompareAndSwap(last, now) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, _ = s.DB.ExecContext(ctx, "DELETE FROM phoenix_rate_limits WHERE reset_at <= NOW(6) - INTERVAL 1 MINUTE")
	}()
}

func (s *DBLimits) warn(err error) {
	if s.Log != nil {
		s.warned.Do(func() {
			s.Log.Warn("rate limits fall back to memory: the phoenix_rate_limits table cannot be used", "error", err)
		})
	}
}

func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }
