package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// A quota group keeps its own index beside its entries: a sorted set of members
// scored by expiry, a hash of their sizes and the running total. The scripts
// change the entry and the index together, so concurrent writers cannot overrun
// the quota between a check and a write.
//
// KEYS: entry, expiries, sizes, total.
var setWithinQuotaScript = redis.NewScript(`
local member, value = ARGV[1], ARGV[2]
local ttl, now = tonumber(ARGV[3]), tonumber(ARGV[4])
local maxKeys, maxBytes, size = tonumber(ARGV[5]), tonumber(ARGV[6]), tonumber(ARGV[7])

local function forget(m)
  local n = redis.call('HGET', KEYS[3], m)
  if n then
    redis.call('DECRBY', KEYS[4], n)
    redis.call('HDEL', KEYS[3], m)
  end
  redis.call('ZREM', KEYS[2], m)
end

for _, m in ipairs(redis.call('ZRANGEBYSCORE', KEYS[2], '-inf', now, 'LIMIT', 0, 1000)) do
  forget(m)
end
forget(member)

if (maxKeys > 0 and redis.call('ZCARD', KEYS[2]) >= maxKeys) or
   (maxBytes > 0 and tonumber(redis.call('GET', KEYS[4]) or '0') + size > maxBytes) then
  -- The older value goes too: serving it after a refused write would be stale.
  redis.call('DEL', KEYS[1])
  return 0
end

redis.call('SET', KEYS[1], value, 'PX', ttl)
redis.call('ZADD', KEYS[2], now + ttl, member)
redis.call('HSET', KEYS[3], member, size)
redis.call('INCRBY', KEYS[4], size)
local last = redis.call('ZRANGE', KEYS[2], -1, -1, 'WITHSCORES')[2]
for i = 2, 4 do
  redis.call('PEXPIREAT', KEYS[i], last)
end
return 1
`)

var deleteWithinQuotaScript = redis.NewScript(`
local n = redis.call('HGET', KEYS[3], ARGV[1])
if n then
  redis.call('DECRBY', KEYS[4], n)
  redis.call('HDEL', KEYS[3], ARGV[1])
end
redis.call('ZREM', KEYS[2], ARGV[1])
redis.call('DEL', KEYS[1])
return 1
`)

func (s *Store) quotaKeys(group, member string) []string {
	index := s.ns + "quota:" + group
	return []string{s.ns + group + member, index + "expiries", index + "sizes", index + "total"}
}

// SetWithinQuota is Set for the key group+member, refused (false) when it would
// take the group past maxKeys entries or maxBytes bytes of keys and encoded
// values. A limit of 0 is no limit. A refused write removes any older value.
// ttl must be positive, so that every entry leaves the quota again.
func (s *Store) SetWithinQuota(ctx context.Context, group, member string, val any, ttl time.Duration, maxKeys int, maxBytes int64) (bool, error) {
	data, err := json.Marshal(val)
	if err != nil {
		return false, fmt.Errorf("cache: marshal %q: %w", group+member, err)
	}
	stored, err := setWithinQuotaScript.Run(ctx, s.client, s.quotaKeys(group, member),
		member, data, ttl.Milliseconds(), time.Now().UnixMilli(), maxKeys, maxBytes, len(member)+len(data)).Int()
	if err != nil {
		return false, fmt.Errorf("cache: set %q: %w", group+member, err)
	}
	return stored == 1, nil
}

// DeleteWithinQuota removes an entry written by SetWithinQuota.
func (s *Store) DeleteWithinQuota(ctx context.Context, group, member string) error {
	if err := deleteWithinQuotaScript.Run(ctx, s.client, s.quotaKeys(group, member), member).Err(); err != nil {
		return fmt.Errorf("cache: delete %q: %w", group+member, err)
	}
	return nil
}
