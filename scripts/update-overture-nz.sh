#!/bin/sh
# Install as root alongside overpass on the systemd host.
set -eu
PATH=/usr/local/bin:/usr/bin:/bin
cd /var/lib/overpass
exec 9>overture.lock
flock -n 9 || exit 0

overpass -data-format overture-nz -index data.db -index-temp . "$@"

# The indexer publishes a new inode with mode 0600. Record it only after
# restart succeeds, so a failed restart is retried on the next cron run.
current=$(stat -c '%d:%i' data.db)
if [ ! -f overture.served ] || [ "$(cat overture.served)" != "$current" ]; then
    chgrp overpass data.db
    chmod 0640 data.db
    systemctl restart overpass-server
    printf '%s\n' "$current" >overture.served
fi
