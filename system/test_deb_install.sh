#!/bin/bash
# Exercise package contents and postinst in a temporary installation root.
set -euo pipefail
trap 'echo "Debian install test failed at line $LINENO" >&2' ERR

REPO=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
TEST_DIR=$(mktemp -d "${TMPDIR:-/tmp}/dimmy-deb-test.XXXXXXXX")
trap 'rm -rf -- "$TEST_DIR"' EXIT
BUILD="$TEST_DIR/build"
ROOT="$TEST_DIR/root"
CONFIGS=(dimmyd.conf.yaml rules.conf.yaml dimmy.conf)

mkdir -p "$BUILD/html" "$ROOT" "$TEST_DIR/bin"
cp "$REPO/Makefile" "$REPO/deb.control" "$BUILD/"
cp -R "$REPO/system" "$BUILD/system"
for name in "${CONFIGS[@]}"; do
    cp "$REPO/$name.example" "$BUILD/"
done
printf 'test page' > "$BUILD/html/index.html"
# Packaging does not depend on binary contents; skip compilation.
for name in dimmy dimmyd; do
    printf 'test binary' > "$BUILD/$name"
done
if ! make -C "$BUILD" -o all deb VERSION=0.0.0-test ARCH=all > "$TEST_DIR/build.log" 2>&1; then
    cat "$TEST_DIR/build.log" >&2
    exit 1
fi

unpack() {
    dpkg-deb -x "$BUILD/deb/dimmy.deb" "$ROOT"
}

unpack
shopt -s nullglob dotglob
for directory in "$ROOT/etc/dimmy" "$ROOT/var/lib/dimmy"; do
    entries=("$directory"/*)
    [[ ${#entries[@]} -eq 0 ]]
done
dpkg-deb -e "$BUILD/deb/dimmy.deb" "$TEST_DIR/control"
printf '/etc/init.d/dimmyd\n' > "$TEST_DIR/expected-conffiles"
cmp "$TEST_DIR/expected-conffiles" "$TEST_DIR/control/conffiles"

# Redirect install paths and stub account/ownership commands.
for script in postinst prerm postrm; do
sed -e "s|/etc/dimmy|$ROOT/etc/dimmy|g" \
    -e "s|/usr/share/dimmy|$ROOT/usr/share/dimmy|g" \
    -e "s|/var/lib/dimmy|$ROOT/var/lib/dimmy|g" \
    -e "s|/run/systemd/system|$ROOT/run/systemd/system|g" \
    "$TEST_DIR/control/$script" > "$TEST_DIR/$script"
done
for name in chown; do
    printf '#!/bin/sh\nexit 0\n' > "$TEST_DIR/bin/$name"
    chmod 755 "$TEST_DIR/bin/$name"
done
cat > "$TEST_DIR/bin/runuser" <<'STUB'
#!/bin/sh
[ "$1" = -u ] && [ "$2" = dimmy ] && [ "$3" = -- ] || exit 1
shift 3
exec "$@"
STUB
chmod 755 "$TEST_DIR/bin/runuser"
printf '#!/bin/sh\nif [ "$1" = passwd ]; then\n    echo "dimmy:x:999:999::%s:/usr/sbin/nologin"\nfi\n' "$ROOT/var/lib/dimmy" > "$TEST_DIR/bin/getent"
chmod 755 "$TEST_DIR/bin/getent"

# Never call the host's service manager from this isolated test.
SERVICE_LOG="$TEST_DIR/service.log"
export DIMMY_TEST_SERVICE_LOG="$SERVICE_LOG"
for name in deb-systemd-helper deb-systemd-invoke systemctl update-rc.d invoke-rc.d; do
    cat > "$TEST_DIR/bin/$name" <<'STUB'
#!/bin/sh
echo "$(basename "$0") $*" >> "$DIMMY_TEST_SERVICE_LOG"
if [ "$1" = --quiet ] && [ "$2" = was-enabled ] && [ "${DIMMY_TEST_DISABLED:-0}" = 1 ]; then
    exit 1
fi
exit 0
STUB
    chmod 755 "$TEST_DIR/bin/$name"
done
mkdir -p "$ROOT/run/systemd/system"

configure() {
    PATH="$TEST_DIR/bin:$PATH" bash "$TEST_DIR/postinst" configure "$@"
}

configure
grep -Fxq 'deb-systemd-invoke start dimmyd.service' "$SERVICE_LOG"
grep -Fxq 'deb-systemd-helper enable dimmyd.service' "$SERVICE_LOG"
[[ -d "$ROOT/var/lib/dimmy/scripts" ]]
for name in "${CONFIGS[@]}"; do
    cmp "$ROOT/etc/dimmy/$name" "$REPO/$name.example"
    [[ $(stat -c '%a' "$ROOT/etc/dimmy/$name") = 600 ]]
done

CONFIG="$ROOT/etc/dimmy"
SESSION_KEY="$CONFIG/dimmyd.conf.yaml.session-key"
printf 'existing session key' > "$SESSION_KEY"
chmod 600 "$SESSION_KEY"
DATABASE="$ROOT/var/lib/dimmy"
printf '#!/bin/sh\necho custom script\n' > "$DATABASE/scripts/custom.sh"
printf 'custom configuration\n' > "$CONFIG/dimmyd.conf.yaml"
: > "$CONFIG/rules.conf.yaml"
chmod 644 "$CONFIG/dimmyd.conf.yaml" "$CONFIG/rules.conf.yaml"
rm "$CONFIG/dimmy.conf"
ln -s missing-local-config "$CONFIG/dimmy.conf"
# Local examples from older packages must also survive postinst.
printf 'local example' > "$CONFIG/dimmy.conf.example"
for name in dimmy.db dimmy.db-wal dimmy.db-shm; do
    printf 'existing data\000\377' > "$DATABASE/$name"
done
cp -a "$CONFIG" "$TEST_DIR/expected-config"
cp -a "$DATABASE" "$TEST_DIR/expected-database"

for iteration in 1 2; do
    unpack
    configure 0.0.0-test
    grep -Fxq 'deb-systemd-invoke try-restart dimmyd.service' "$SERVICE_LOG"
    for name in dimmyd.conf.yaml rules.conf.yaml dimmy.conf.example; do
        cmp "$CONFIG/$name" "$TEST_DIR/expected-config/$name"
    done
    [[ $(stat -c '%a' "$CONFIG/dimmyd.conf.yaml") = 600 ]]
    [[ $(stat -c '%a' "$CONFIG/rules.conf.yaml") = 600 ]]
    for name in dimmy.db dimmy.db-wal dimmy.db-shm; do
        cmp "$DATABASE/$name" "$TEST_DIR/expected-database/$name"
    done
    cmp "$DATABASE/scripts/custom.sh" "$TEST_DIR/expected-database/scripts/custom.sh"
    [[ -L "$CONFIG/dimmy.conf" ]]
    [[ $(readlink "$CONFIG/dimmy.conf") == missing-local-config ]]
    [[ ! -e "$CONFIG/missing-local-config" ]]
done

# Disabled services stay disabled; upgrade does not stop a running service early.
: > "$SERVICE_LOG"
DIMMY_TEST_DISABLED=1 configure 0.0.0-test
grep -Fxq 'deb-systemd-helper update-state dimmyd.service' "$SERVICE_LOG"
! grep -Fq 'deb-systemd-helper enable ' "$SERVICE_LOG"
PATH="$TEST_DIR/bin:$PATH" sh "$TEST_DIR/prerm" upgrade 0.0.1
! grep -Fq ' stop ' "$SERVICE_LOG"

# Removal stops the service but retains configuration and all user data.
PATH="$TEST_DIR/bin:$PATH" sh "$TEST_DIR/prerm" remove
PATH="$TEST_DIR/bin:$PATH" sh "$TEST_DIR/postrm" remove
grep -Fxq 'deb-systemd-invoke stop dimmyd.service' "$SERVICE_LOG"
cmp "$CONFIG/dimmyd.conf.yaml" "$TEST_DIR/expected-config/dimmyd.conf.yaml"

[[ -f "$SESSION_KEY" ]]

# Purge removes generated config; scripts/history remain recoverable.
PATH="$TEST_DIR/bin:$PATH" sh "$TEST_DIR/postrm" purge
for name in "${CONFIGS[@]}"; do [[ ! -e "$CONFIG/$name" && ! -L "$CONFIG/$name" ]]; done
cmp "$DATABASE/scripts/custom.sh" "$TEST_DIR/expected-database/scripts/custom.sh"
cmp "$DATABASE/dimmy.db" "$TEST_DIR/expected-database/dimmy.db"
grep -Fxq 'deb-systemd-helper purge dimmyd.service' "$SERVICE_LOG"
[[ ! -e "$SESSION_KEY" ]]

# Exercise the SysV path as well.
rmdir "$ROOT/run/systemd/system"
: > "$SERVICE_LOG"
configure
configure 0.0.0-test
PATH="$TEST_DIR/bin:$PATH" sh "$TEST_DIR/prerm" remove
grep -Fxq 'invoke-rc.d dimmyd start' "$SERVICE_LOG"
grep -Fxq 'invoke-rc.d dimmyd try-restart' "$SERVICE_LOG"
grep -Fxq 'invoke-rc.d dimmyd stop' "$SERVICE_LOG"

echo 'Debian lifecycle test passed (install, upgrades, disabled services, remove, purge, systemd and SysV).'
