# dimmy
Dimmy is a little home automation system.

It can control lights and ir senders and supports many kinds of sensors and other devices via MQTT.
Tasmota and zigbee2mqtt devices are supported.

It contains a daemon, a CLI client, a JSON API and a web interface.


## Installation
### Download .deb packages (Version 0.12.7)

* [amd64](http://deb.flupps.net/pool/main/d/dimmy/dimmy_0.12.7_amd64.deb)
* [arm64](http://deb.flupps.net/pool/main/d/dimmy/dimmy_0.12.7_arm64.deb)
* [armhf](http://deb.flupps.net/pool/main/d/dimmy/dimmy_0.12.7_armhf.deb)
* [i386](http://deb.flupps.net/pool/main/d/dimmy/dimmy_0.12.7_i386.deb)

## Package lifecycle

Installation enables and starts `dimmyd`. Upgrades restart it if it is running;
administrator-disabled or stopped services remain disabled or stopped. Removal
stops the service and preserves configuration. Purge removes the three generated
configuration files in `/etc/dimmy`, but preserves `/var/lib/dimmy`, including
scripts and history, and the `dimmy` account so retained data keeps its ownership.

## Development and release checks

The daemon builds from the repository root; the CLI lives in `cmd/dimmy`.
Run `make all` to build both, or `make deb VERSION=... ARCH=...` to build a package.

`make check` runs formatting checks, `go vet`, all Go tests (including server and
security tests), JavaScript tests, isolated package lifecycle tests, and the Go
race detector. It requires Go as specified in `go.mod`, a C compiler for race
tests, Node.js, Bash, Make, and `dpkg-deb`. `make test` omits formatting, vet, and
race checks. The isolated packaging tests do not install packages on the host.

GitHub Actions runs the checks, builds amd64/arm64/armhf/i386 packages, and tests
real installation, upgrade, startup, disabled-service handling, removal, and purge
on disposable Ubuntu 22.04 and 24.04 runners. `system/test_deb_lifecycle.sh` is
destructive and is only for disposable systemd VMs with a running MQTT broker;
the workflow runs it automatically. These checks do not assert that every Debian
or Ubuntu release is supported.

