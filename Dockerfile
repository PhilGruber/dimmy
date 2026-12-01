# syntax=docker/dockerfile:1
FROM golang:1.26-alpine AS build
ARG VERSION=0.0.0-docker
ARG JQUERY_SHA256=
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# The web UI needs jQuery (the Makefile fetches it the same way).
RUN wget -q https://code.jquery.com/jquery-3.4.1.min.js -O html/assets/jquery.js \
 && if [ -n "$JQUERY_SHA256" ]; then echo "$JQUERY_SHA256  html/assets/jquery.js" | sha256sum -c -; fi
# modernc.org/sqlite is pure Go, so a static CGO-free build works.
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.AppVersion=${VERSION}" -o /out/dimmyd . \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.AppVersion=${VERSION}" -o /out/dimmy ./cmd/dimmy

FROM alpine:3.21
# bash/curl so scripts in /home/dimmy/scripts (shell device) have a usable interpreter.
RUN apk add --no-cache bash curl tzdata ca-certificates \
 && addgroup -S dimmy \
 && adduser -S -G dimmy -h /home/dimmy -s /sbin/nologin dimmy \
 && mkdir -p /etc/dimmy /var/lib/dimmy /home/dimmy/scripts /usr/share/dimmy/defaults \
 && chown -R dimmy:dimmy /etc/dimmy /var/lib/dimmy /home/dimmy
COPY --from=build /out/dimmyd /out/dimmy /usr/bin/
COPY --from=build /src/html/ /usr/share/dimmy/
COPY dimmyd.conf.yaml.example rules.conf.yaml.example /usr/share/dimmy/defaults/
COPY docker/entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod 755 /usr/local/bin/entrypoint.sh

ENV HOME=/home/dimmy DIMMY_MQTT_SERVER=mosquitto
USER dimmy
# /etc/dimmy must be writable: the daemon stores its session key there and
# rewrites the config/rules when devices or rules are edited in the UI.
VOLUME ["/etc/dimmy", "/var/lib/dimmy", "/home/dimmy/scripts"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s \
  CMD wget -q -O /dev/null --header="Authorization: Basic $(printf 'dimmy:%s' "$(sed -n 's/^user_password: *\"\{0,1\}\([^\"]*\)\"\{0,1\}$/\1/p' /etc/dimmy/dimmyd.conf.yaml)" | base64)" http://127.0.0.1:8080/api/status || exit 1
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
CMD ["dimmyd"]
