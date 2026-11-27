#!/bin/bash
# Destructive integration test: run only on a disposable CI VM with systemd.
set -euo pipefail
trap 'echo "Debian lifecycle integration failed at line $LINENO" >&2' ERR
[[ ${DIMMY_PACKAGE_TEST:-0} == 1 && $(id -u) == 0 ]] || {
    echo 'Run as root on a disposable VM with DIMMY_PACKAGE_TEST=1.' >&2
    exit 1
}
[[ $# == 2 && -d /run/systemd/system ]] || { echo 'Expected OLD.deb NEW.deb and running systemd.' >&2; exit 1; }
for package in "$@"; do [[ $(dpkg-deb -f "$package" Package) == dimmy ]]; done
! dpkg-query -W -f='${Status}' dimmy 2>/dev/null | grep -q 'install ok installed'

wait_for_service() {
    for attempt in $(seq 1 30); do
        if systemctl is-active --quiet dimmyd && curl -fsS http://127.0.0.1:8080/api/status >/dev/null; then return; fi
        sleep 1
    done
    echo 'dimmyd did not become ready' >&2
    return 1
}

dpkg -i "$1"
wait_for_service
systemctl is-enabled --quiet dimmyd
[[ $(systemctl show -p User --value dimmyd) == dimmy ]]
old_pid=$(systemctl show -p MainPID --value dimmyd)
printf '\n# lifecycle-preservation-marker\n' >> /etc/dimmy/dimmyd.conf.yaml
config_hash=$(sha256sum /etc/dimmy/dimmyd.conf.yaml)
printf '#!/bin/sh\necho preserved\n' > /var/lib/dimmy/scripts/lifecycle-test.sh
chmod 755 /var/lib/dimmy/scripts/lifecycle-test.sh
sqlite3 -cmd '.timeout 5000' /var/lib/dimmy/dimmy.db "INSERT INTO sensor_history(device,sensor,value,timestamp) VALUES('lifecycle-test','temperature',21.5,datetime('now'));"

dpkg -i "$2"
wait_for_service
[[ $(systemctl show -p MainPID --value dimmyd) != "$old_pid" ]]
[[ $(sha256sum /etc/dimmy/dimmyd.conf.yaml) == "$config_hash" ]]
[[ -x /var/lib/dimmy/scripts/lifecycle-test.sh ]]
[[ $(sqlite3 /var/lib/dimmy/dimmy.db "SELECT value FROM sensor_history WHERE device='lifecycle-test';") == 21.5 ]]

# Reinstalling/upgrading must respect an explicitly stopped, disabled service.
systemctl disable --now dimmyd
dpkg -i "$2"
! systemctl is-active --quiet dimmyd
! systemctl is-enabled --quiet dimmyd

systemctl enable --now dimmyd
wait_for_service
dpkg --remove dimmy
! systemctl is-active --quiet dimmyd
[[ -f /etc/dimmy/dimmyd.conf.yaml ]]
[[ -f /var/lib/dimmy/dimmy.db && -f /var/lib/dimmy/scripts/lifecycle-test.sh ]]
dpkg --purge dimmy
[[ ! -e /etc/dimmy/dimmyd.conf.yaml ]]
[[ ! -e /etc/dimmy/rules.conf.yaml ]]
[[ ! -e /etc/dimmy/dimmy.conf ]]
[[ -f /var/lib/dimmy/dimmy.db && -f /var/lib/dimmy/scripts/lifecycle-test.sh ]]
echo 'Real Debian package lifecycle test passed.'
