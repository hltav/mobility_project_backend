package cache

import (
	"context"
	"encoding/json"
	"time"
)

const acquirePositionsLease = `
if redis.call('EXISTS', KEYS[1]) == 1
   or redis.call('EXISTS', KEYS[2]) == 1 then
    return 0
end

redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[2])
return 1
`

const finishPositionsLease = `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
    return 0
end

if ARGV[2] == '1' then
    redis.call('SET', KEYS[3], ARGV[3], 'PX', ARGV[4])
end

redis.call('SET', KEYS[2], '1', 'PX', ARGV[5])
redis.call('DEL', KEYS[1])

return 1
`

func (c *Client) AcquirePositionsLease(
	ctx context.Context,
	cl int,
	token string,
	lease time.Duration,
) (bool, error) {
	key := KeyBusesForLine(cl)

	result, err := c.rdb.Eval(
		ctx,
		acquirePositionsLease,
		[]string{
			key + ":lease",
			key + ":cooldown",
		},
		token,
		lease.Milliseconds(),
	).Int64()

	return result == 1, err
}

func (c *Client) FinishPositionsLease(
	ctx context.Context,
	cl int,
	token string,
	success bool,
	snapshot []CachedBusPosition,
	cooldown time.Duration,
) (bool, error) {
	key := KeyBusesForLine(cl)

	payload, err := json.Marshal(snapshot)
	if err != nil {
		return false, err
	}

	status := 0
	if success {
		status = 1
	}

	result, err := c.rdb.Eval(
		ctx,
		finishPositionsLease,
		[]string{
			key + ":lease",
			key + ":cooldown",
			key,
		},
		token,
		status,
		string(payload),
		TTLBuses.Milliseconds(),
		cooldown.Milliseconds(),
	).Int64()

	return result == 1, err
}
