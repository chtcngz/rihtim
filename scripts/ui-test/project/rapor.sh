#!/bin/sh
# One request: its lines are read away, then the answer is asked from the database.
while read -r line && [ "${#line}" -gt 1 ]; do :; done
n=$(psql -Atc "select count(*) from siparis, pg_sleep(1.5) where notlar <> 'gizli-not'")
printf 'HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %s\r\nConnection: close\r\n\r\n{"adet":%s}' $((${#n} + 9)) "$n"
