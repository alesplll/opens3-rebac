-- One hash per user. Each login owns one field with its own JWT expiry.
local key = KEYS[1]
local op, family, presented, expires, replacement, nextExpiry = unpack(ARGV)
local now = tonumber(redis.call('TIME')[1])
if tonumber(expires) <= now then return 0 end

local current = redis.call('HGET', key, family)
if op == 'start' then
    if current then return 0 end
    replacement, nextExpiry = presented, expires
else
    if not current then return 0 end
    if current ~= presented then
        -- A signed, unexpired predecessor was reused. Kill only this family.
        redis.call('HDEL', key, family)
        return -1
    end
    if op == 'check' then return 1 end
    if op == 'logout' then return redis.call('HDEL', key, family) end
    if op == 'revoke_all' then return redis.call('DEL', key) end
    if op ~= 'rotate' or tonumber(nextExpiry) <= now then return 0 end
end

redis.call('HSET', key, family, replacement)
-- Lua runtime errors do not roll back earlier writes. Remove the field on error.
local ttl = redis.pcall('HEXPIREAT', key, nextExpiry, 'FIELDS', 1, family)
if ttl[1] ~= 1 then
    redis.call('HDEL', key, family)
    return redis.error_reply('cannot expire refresh session')
end
return 1
