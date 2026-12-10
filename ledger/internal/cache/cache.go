// Package cache keeps reports and budget lists in Redis. The cache is optional and
// fail-open: an error is counted and logged, and the caller reads PostgreSQL instead.
package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/DITLEKS/GO_Project/ledger/internal/domain"
)

// TTL is the lifetime of every cached value.
const TTL = 30 * time.Second

// opTimeout bounds one Redis call, so a slow cache never slows a request noticeably.
const opTimeout = 200 * time.Millisecond

// Client implements domain.ReportCache and domain.BudgetCache.
type Client struct {
	redis   *redis.Client
	metrics Metrics
}

var (
	_ domain.ReportCache = (*Client)(nil)
	_ domain.BudgetCache = (*Client)(nil)
)

// Open reads REDIS_ADDR, REDIS_DB and REDIS_PASSWORD. A wrong value is an error;
// an unreachable server is not: the client reconnects by itself later.
func Open(ctx context.Context) (*Client, error) {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "localhost:6379"
	}
	db := 0
	if raw := os.Getenv("REDIS_DB"); raw != "" {
		var err error
		db, err = strconv.Atoi(raw)
		if err != nil || db < 0 {
			return nil, fmt.Errorf("REDIS_DB must be a non-negative integer")
		}
	}
	c := &Client{redis: redis.NewClient(&redis.Options{
		Addr: addr, DB: db, Password: os.Getenv("REDIS_PASSWORD"),
		DialTimeout: opTimeout, ReadTimeout: opTimeout, WriteTimeout: opTimeout, PoolTimeout: opTimeout,
		MaxRetries: -1, ContextTimeoutEnabled: true,
	})}
	pingCtx, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	if err := c.redis.Ping(pingCtx).Err(); err != nil {
		log.Printf("Redis at %s is unavailable, working without cache for now: %v", addr, err)
	} else {
		log.Printf("Ledger: connected to Redis (cache TTL %s)", TTL)
	}
	return c, nil
}

// Close closes the connection pool.
func (c *Client) Close() error { return c.redis.Close() }

// Metrics returns the hit/miss/error counters of this client.
func (c *Client) Metrics() *Metrics { return &c.metrics }

// The version comes from PostgreSQL and changes with every write of the user.
func reportKey(ctx context.Context, version int64, from, to string) string {
	return fmt.Sprintf("report:summary:v2:u%d:v%d:%s:%s", domain.UserFromContext(ctx), version, from, to)
}

// GetReport returns the cached report of the user for this period and data version.
func (c *Client) GetReport(ctx context.Context, version int64, from, to string) (domain.ReportSummary, bool) {
	var r domain.ReportSummary
	key := reportKey(ctx, version, from, to)
	ok := c.get(ctx, "report", key, &c.metrics.report, func(data []byte) bool {
		return json.Unmarshal(data, &r) == nil && r.From == from && r.To == to && r.Categories != nil
	})
	if !ok {
		return domain.ReportSummary{}, false
	}
	return r, true
}

// SetReport stores a calculated report for TTL.
func (c *Client) SetReport(ctx context.Context, version int64, r domain.ReportSummary) {
	c.set(ctx, reportKey(ctx, version, r.From, r.To), r, &c.metrics.report)
}

// The generation of the budget list grows after every budget write. A list that was
// read before a write is stored under the old generation and is never used again.
func budgetGenerationKey(ctx context.Context) string {
	return fmt.Sprintf("budgets:u%d:generation", domain.UserFromContext(ctx))
}

func budgetKey(ctx context.Context, generation string) string {
	return fmt.Sprintf("budgets:u%d:g%s", domain.UserFromContext(ctx), generation)
}

// GetBudgets returns the cached list. The generation must be passed to SetBudgets
// after a miss; it is empty when Redis is unavailable.
func (c *Client) GetBudgets(ctx context.Context) ([]domain.Budget, string, bool) {
	opCtx, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	generation, err := c.redis.Get(opCtx, budgetGenerationKey(ctx)).Result()
	if errors.Is(err, redis.Nil) {
		generation = "0"
	} else if err != nil {
		c.metrics.budget.errors.Add(1)
		log.Printf("budget cache unavailable: %v", err)
		return nil, "", false
	}
	var list []domain.Budget
	key := budgetKey(ctx, generation)
	ok := c.get(ctx, "budget", key, &c.metrics.budget, func(data []byte) bool {
		return json.Unmarshal(data, &list) == nil && list != nil
	})
	if !ok {
		return nil, generation, false
	}
	return list, generation, true
}

// SetBudgets stores the list read from PostgreSQL.
func (c *Client) SetBudgets(ctx context.Context, generation string, list []domain.Budget) {
	if generation == "" {
		return
	}
	c.set(ctx, budgetKey(ctx, generation), list, &c.metrics.budget)
}

// InvalidateBudgets is called after a budget of the user was saved.
func (c *Client) InvalidateBudgets(ctx context.Context) {
	opCtx, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	if err := c.redis.Incr(opCtx, budgetGenerationKey(ctx)).Err(); err != nil {
		c.metrics.budgetInvalidationErrors.Add(1)
		log.Printf("budget cache invalidation failed (TTL limits staleness): %v", err)
	}
}

// get reads a key; decode reports whether the stored bytes are a valid value.
func (c *Client) get(ctx context.Context, name, key string, n *counters, decode func([]byte) bool) bool {
	opCtx, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	data, err := c.redis.Get(opCtx, key).Bytes()
	switch {
	case errors.Is(err, redis.Nil):
		n.misses.Add(1)
		log.Printf("%s cache miss: %s", name, key)
	case err != nil:
		n.errors.Add(1)
		log.Printf("cache read failed: %v", err)
	case !decode(data):
		n.errors.Add(1)
		log.Printf("cache value is broken: %s", key)
	default:
		n.hits.Add(1)
		log.Printf("%s cache hit: %s", name, key)
		return true
	}
	return false
}

func (c *Client) set(ctx context.Context, key string, value any, n *counters) {
	data, err := json.Marshal(value)
	if err == nil {
		opCtx, cancel := context.WithTimeout(ctx, opTimeout)
		defer cancel()
		err = c.redis.Set(opCtx, key, data, TTL).Err()
	}
	if err != nil {
		n.writeErrors.Add(1)
		log.Printf("cache write failed: %v", err)
	}
}
