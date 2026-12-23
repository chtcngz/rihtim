-- EVAL_RO. SELECT inside the script makes a failed DB
-- selection fatal. The value, type and expiry are from one atomic read.
local db, mode, cursor, length, key = unpack(ARGV)
if #key ~= tonumber(length) then return 'INVALID' end
if db ~= '0' then redis.call('SELECT',db) end
local info = redis.pcall('INFO','server')
local run = type(info)=='string' and info:match('run_id:(%x+)') or ''
local expiry = ''
local kind, ttl, size, nextCursor, items = 'keys', -1, 0, '0', {}
if mode == 'scan' then
    local page = redis.call('SCAN',cursor,'MATCH',key,'COUNT',80)
    nextCursor, items = page[1], page[2]
    size = redis.call('DBSIZE')
else
    kind = redis.call('TYPE',key).ok
    ttl = redis.call('PTTL',key)
    local deadline = redis.pcall('PEXPIRETIME',key)
    if type(deadline)=='number' and deadline < 9007199254740991 then expiry = string.format('%.0f',deadline) end
    if kind == 'string' then
        size = redis.call('STRLEN',key)
        items = {redis.call('GETRANGE',key,0,65535)}
    elseif kind == 'list' or kind == 'zset' then
        local start = tonumber(cursor)
        if kind == 'list' then
            size = redis.call('LLEN',key)
            items = redis.call('LRANGE',key,start,start+39)
        else
            size = redis.call('ZCARD',key)
            items = redis.call('ZRANGE',key,start,start+39,'WITHSCORES')
        end
        if start+40 < size then nextCursor = tostring(start+40) end
    elseif kind == 'hash' or kind == 'set' then
        local hash = kind == 'hash'
        size = redis.call(hash and 'HLEN' or 'SCARD',key)
        local page = redis.call(hash and 'HSCAN' or 'SSCAN',key,cursor,'COUNT',40)
        nextCursor, items = page[1], page[2]
    elseif kind == 'stream' then
        size = redis.call('XLEN',key)
        local rows = redis.call('XRANGE',key,cursor=='0' and '-' or '('..cursor,'+','COUNT',21)
        for i,row in ipairs(rows) do
            if i==21 then nextCursor=rows[20][1]; break end
            for j=1,#row[2],2 do
                items[#items+1]=row[1]
                items[#items+1]=row[2][j]
                items[#items+1]=row[2][j+1]
            end
        end
    end
    if kind ~= 'string' and kind ~= 'none' then
        -- A page alone cannot detect edits to the rest of the collection.
        -- Only issue a change ticket for bounded, complete serializations.
        local mem=redis.pcall('MEMORY','USAGE',key)
        if expiry~='' and size<=4096 and type(mem)=='number' and mem<=1048576 then
            local dump=redis.pcall('DUMP',key)
            if type(dump)=='string' and #dump<=1048576 then
                expiry=expiry..'|'..kind..'|'..redis.sha1hex(dump)
            else expiry='' end
        else expiry='' end
    end
end
-- Length framing keeps empty strings, NUL, newlines and invalid UTF-8 intact.
local parts = {kind, string.format('%.0f',ttl), tostring(size), nextCursor, run, expiry}
local bytes = 0
for _,v in ipairs(items) do
    bytes = bytes + #v
    if #v > 65536 or bytes > 262144 or #parts >= 2054 then return 'LIMIT' end
    parts[#parts+1] = v
end
for i,v in ipairs(parts) do parts[i] = #v..':'..v end
return 'R2'..table.concat(parts)
