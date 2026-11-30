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

## Password protection

Set `user_password: "your-password"` in `dimmyd.conf.yaml` and restart `dimmyd` to require the password on the web interface and HTTP API. Omit it or leave it empty to keep password protection disabled. Restrict access to any configuration file that contains the password.

The browser redirects to a sign-in page and returns to the requested page after sign-in. Dimmy sessions have no server-side expiry and the browser cookie renews on page visits. Browsers can expire the cookie after extended inactivity or clear it when browser data is deleted. Dimmy stores the session signing key in a private `dimmyd.conf.yaml.session-key` file next to the daemon config so sessions survive restarts. The daemon needs write access to this directory the first time it starts with password protection enabled. Changing the password invalidates cookies issued for the previous password.

The CLI accepts `--password`, `DIMMY_PASSWORD`, or `password=your-password` in `dimmy.conf`, in that order of precedence. For example, with `DIMMY_PASSWORD` already set, run `dimmy --list`.

Other API clients can use HTTP Basic authentication with the username `dimmy` and the configured password. For example, `curl --user dimmy http://localhost:8080/api/status` prompts for the password. The built-in listener and CLI use HTTP, so use a trusted network for direct access or put the web interface and API behind HTTPS. If a proxy terminates HTTPS, have it set `X-Forwarded-Proto: https` so Dimmy marks the cookie Secure.
