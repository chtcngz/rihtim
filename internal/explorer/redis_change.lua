-- No writes before all comparisons succeed.
-- Exactly one mutating command, including for expiry changes. The only
-- exception restores the own expiry of a hash field, which HSET drops.
local db, action, run, expiry, duration, klen, olen, length, payload = unpack(ARGV)
if #payload ~= tonumber(length) then return 'INVALID' end
local info = redis.call('INFO','server')
-- Valkey 8 and later say server_mode.
local mode = info:match('redis_mode:(%a+)') or info:match('server_mode:(%a+)')
if info:match('run_id:(%x+)') ~= run or (mode ~= 'standalone' and #KEYS~=1) then
    return 'CONFLICT'
end
if db ~= '0' then redis.call('SELECT',db) end
klen, olen = tonumber(klen), tonumber(olen)
local key = payload:sub(1,klen)
local old = payload:sub(klen+1,klen+olen)
local value = payload:sub(klen+olen+1)
if #KEYS==1 and KEYS[1]~=key then return 'INVALID' end
local function result(reply)
    if not reply or reply == 0 then return 'CONFLICT' end
    return 'APPLIED'
end
if action == 'create' then
    return result(redis.call('SET',key,value,'NX'))
end
local op,kind=action:match('^(%a+):(%a+)$')
if op=='create' then
    if redis.call('EXISTS',key)~=0 then return 'CONFLICT' end
else
    local expected=expiry:match('|(%a+)|') or 'string'
    if redis.call('TYPE',key).ok~=expected or (kind and kind~=expected) then return 'CONFLICT' end
    local deadline=redis.call('PEXPIRETIME',key)
    if deadline>=9007199254740991 then return 'CONFLICT' end
    local current=string.format('%.0f',deadline)
    if expected=='string' then
        if redis.call('STRLEN',key)~=olen or redis.call('GET',key)~=old then return 'CONFLICT' end
    else
        if redis.call('MEMORY','USAGE',key)>1048576 then return 'CONFLICT' end
        current=current..'|'..expected..'|'..redis.sha1hex(redis.call('DUMP',key))
    end
    if current~=expiry then return 'CONFLICT' end
end
if op=='add' then
    local found
    if kind=='hash' then found=redis.call('HEXISTS',key,old)
    elseif kind=='set' then found=redis.call('SISMEMBER',key,old)
    elseif kind=='zset' then found=redis.call('ZSCORE',key,old) and 1 or 0
    else return 'INVALID' end
    if found~=0 then return 'EXISTS' end
end
if op=='put' or op=='create' or op=='add' then
    if kind=='hash' then
        -- Redis 7.4 and later. Only a server without the command may go on:
        -- any other error (no permission) could hide an expiry.
        local at=redis.pcall('HPEXPIRETIME',key,'FIELDS',1,old)
        if type(at)=='table' and at.err and not string.find(string.lower(at.err),'unknown',1,true) then return at end
        at=type(at)=='table' and not at.err and tonumber(at[1]) or -1
        if at>0 then
            -- Setting the same time first changes nothing, but fails before
            -- the write if this user may not set it.
            local keep=string.format('%.0f',at)
            redis.call('HPEXPIREAT',key,keep,'FIELDS',1,old)
            redis.call('HSET',key,old,value)
            redis.call('HPEXPIREAT',key,keep,'FIELDS',1,old)
        else redis.call('HSET',key,old,value) end
    elseif kind=='set' then redis.call('SADD',key,old)
    elseif kind=='zset' then redis.call('ZADD',key,value,old)
    elseif kind=='list' then
        if old=='' then redis.call('RPUSH',key,value)
        elseif tonumber(old)<redis.call('LLEN',key) then redis.call('LSET',key,old,value)
        else return 'INVALID' end
    elseif kind=='stream' then redis.call('XADD',key,'*',old,value)
    else return 'INVALID' end
    return 'APPLIED'
elseif op=='remove' then
    if kind=='hash' then return result(redis.call('HDEL',key,old)) end
    if kind=='set' then return result(redis.call('SREM',key,old)) end
    if kind=='zset' then return result(redis.call('ZREM',key,old)) end
    if kind=='stream' then return result(redis.call('XDEL',key,old)) end
    if kind=='list' then
        local item=redis.call('LINDEX',key,old)
        if not item then return 'INVALID' end
        -- LREM can only identify an occurrence from one end. Refuse
        -- ambiguous middle duplicates rather than remove another row.
        if redis.call('LPOS',key,item)==tonumber(old) then return result(redis.call('LREM',key,1,item)) end
        if redis.call('LPOS',key,item,'RANK',-1)==tonumber(old) then return result(redis.call('LREM',key,-1,item)) end
    end
    return 'INVALID'
end
if action == 'update' then return result(redis.call('SET',key,value,'XX','KEEPTTL')) end
if action == 'delete' then return result(redis.call('DEL',key)) end
if action == 'expire' and tonumber(duration)>0 then return result(redis.call('PEXPIRE',key,duration)) end
if action == 'persist' then return result(redis.call('PERSIST',key)) end
return 'INVALID'
