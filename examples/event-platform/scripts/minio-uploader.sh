#!/bin/bash
# Creates the reports bucket, then every UPLOAD_INTERVAL seconds uploads a small CSV report,
# lists the bucket and removes reports older than ten minutes.
set -u
until mc alias set local "${MINIO_ENDPOINT:-http://minio:9000}" "$MINIO_ACCESS_KEY" "$MINIO_SECRET_KEY" >/dev/null 2>&1; do
  echo "waiting for minio"; sleep 2
done
mc mb --ignore-existing "local/${MINIO_BUCKET:-reports}"
mc anonymous set download "local/${MINIO_BUCKET:-reports}/public" >/dev/null 2>&1 || true
n=0
while true; do
  n=$((n + 1))
  stamp=$(date -u +%Y%m%dT%H%M%SZ)
  file=/tmp/report-$stamp.csv
  {
    echo "metric,value"
    echo "orders,$((RANDOM % 1000))"
    echo "payments,$((RANDOM % 900))"
    echo "errors,$((RANDOM % 20))"
  } > "$file"
  mc cp --quiet "$file" "local/${MINIO_BUCKET:-reports}/daily/report-$stamp.csv" >/dev/null
  rm -f "$file"
  echo "$(date -u +%Y-%m-%dT%H:%M:%SZ) INFO  minio-uploader  upload #$n report-$stamp.csv, bucket now holds $(mc ls --recursive "local/${MINIO_BUCKET:-reports}" | wc -l) objects"
  mc rm --recursive --force --older-than 10m "local/${MINIO_BUCKET:-reports}/daily" >/dev/null 2>&1 || true
  sleep "${UPLOAD_INTERVAL:-15}"
done
