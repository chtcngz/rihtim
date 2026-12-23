-- A fixed diagnostic script. Only Go-validated commands reach this entry.
local db, op, cursor, length, data = unpack(ARGV)
if #data~=tonumber(length) then return 'INVALID' end
if db~='0' then redis.call('SELECT',db) end
local out, size, nextCursor={},0,'0'
local function add(v) out[#out+1]=tostring(v) end
if op=='memory' then
    local p=redis.call('SCAN',cursor,'MATCH',data,'COUNT',80)
    nextCursor=p[1]
    size=redis.call('DBSIZE')
    for _,k in ipairs(p[2]) do
        local usage=redis.call('MEMORY','USAGE',k)
        if usage then add(k); add(redis.call('TYPE',k).ok); add(usage) end
    end
elseif op=='slow' then
    for _,row in ipairs(redis.call('SLOWLOG','GET',50)) do
        -- Exclude command arguments, client addresses and user names.
        add(row[1]); add(row[2]); add(row[3]); add(row[4][1])
    end
elseif op=='stats' then
    for _,section in ipairs({'server','clients','cpu','memory','stats','replication','keyspace'}) do
        for name,v in redis.call('INFO',section):gmatch('([%w_]+):([^\r\n]+)') do
            if name:match('^db%d+$') or name:match('^used_cpu_') or name:match('^used_memory') or
               name:match('^instantaneous_') or name:match('^keyspace_') or
               name=='redis_version' or name=='role' or name=='total_commands_processed' or
               name=='connected_clients' or name=='uptime_in_seconds' or name=='maxmemory' or
               name=='evicted_keys' or name=='expired_keys' or name=='mem_fragmentation_ratio' then
                add(name); add(v)
            end
        end
    end
else
    local args=cjson.decode(data)
    if args[1]=='GET' and redis.call('STRLEN',args[2])>65536 then return 'LIMIT' end
    if args[1]=='HGET' and redis.call('HSTRLEN',args[2],args[3])>65536 then return 'LIMIT' end
    local result=redis.call(unpack(args))
    local function flatten(v)
        if type(v)=='table' then
            if v.ok then add(v.ok) else for _,x in ipairs(v) do flatten(x) end end
        elseif v==false then add('(nil)')
        elseif type(v)=='number' then add(string.format('%.0f',v))
        else add(v) end
    end
    flatten(result)
end
local parts={op,'-1',tostring(size),nextCursor,'',''}
local bytes=0
for _,v in ipairs(out) do
    bytes=bytes+#v
    if #v>65536 or bytes>262144 or #parts>=2054 then return 'LIMIT' end
    parts[#parts+1]=v
end
for i,v in ipairs(parts) do parts[i]=#v..':'..v end
return 'R2'..table.concat(parts)
