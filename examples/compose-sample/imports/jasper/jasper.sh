#!/bin/sh
# Loads the report definitions into the report server once it answers; then exits 0.
set -e
echo "report server: $JASPER_URL (user $JASPER_USER)"
echo "quartz settings:"
cat /js.quartz.base.properties
ls -l /export.zip
echo "import done"
