#!/bin/sh
# First-run setup: create a config with a random web password if none exists.
set -eu
umask 077
CFG=/etc/dimmy/dimmyd.conf.yaml

if [ ! -e "$CFG" ]; then
    PASSWORD=${DIMMY_PASSWORD:-$(head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 20)}
    cat > "$CFG" <<CONF
mqtt_server: ${DIMMY_MQTT_SERVER}
# mqtt_username: "dimmy"
# mqtt_password: "your-password"
user_password: "${PASSWORD}"
port: 8080
webroot: /usr/share/dimmy
database_path: /var/lib/dimmy/dimmy.db
devices: []
CONF
    echo "=============================================================="
    echo " Created $CFG"
    echo " Web UI login (user: dimmy / password): ${PASSWORD}"
    echo " Change it in the config file; keep it secret."
    echo "=============================================================="
fi
[ -e /etc/dimmy/rules.conf.yaml ] || cp /usr/share/dimmy/defaults/rules.conf.yaml.example /etc/dimmy/rules.conf.yaml

exec "$@"
