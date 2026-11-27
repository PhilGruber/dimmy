VERSION ?= 0.0.0-dev

.PHONY: all client server jquery install test test-go test-race test-js test-package vet fmt-check check clean deb

all: client server jquery

client:
	go build -ldflags "-X main.AppVersion=$(VERSION)" -o dimmy ./cmd/dimmy

server: jquery
	go build -ldflags "-X main.AppVersion=$(VERSION)" -o dimmyd .

clean:
	rm dimmy dimmyd html/assets/jquery.js
	rm -rf deb
	rm dimmy_*.deb

jquery: html/assets/jquery.js

html/assets/jquery.js:
	wget https://code.jquery.com/jquery-3.4.1.min.js -O html/assets/jquery.js

install:
	install -m 755 dimmy dimmyd /usr/bin/
	mkdir -p /etc/dimmy /usr/share/dimmy/defaults /var/lib/dimmy
	cp dimmyd.conf.yaml.example rules.conf.yaml.example dimmy.conf.example /usr/share/dimmy/defaults/
	cp -R html/* /usr/share/dimmy
	install -D -m 755 system/dimmyd.init /etc/init.d/dimmyd
	install -D -m 644 system/dimmyd.service /lib/systemd/system/dimmyd.service
	bash system/dimmy.postinst configure

test: test-go test-js test-package

test-go:
	go test ./...

test-race:
	go test -race ./...

test-js:
	@for script in html/assets/*.js; do node --check "$$script" || exit; done
	node --test system/*.test.js

test-package:
	@for script in system/dimmy.postinst system/test*.sh; do bash -n "$$script" || exit; done
	@for script in system/dimmy.prerm system/dimmy.postrm system/dimmyd.init; do sh -n "$$script" || exit; done
	bash system/test_deb_install.sh

vet:
	go vet ./...

fmt-check:
	@unformatted=$$(git ls-files -co --exclude-standard '*.go' | sort -u | while IFS= read -r file; do if [ -f "$$file" ]; then gofmt -l "$$file"; fi; done); test -z "$$unformatted" || { printf 'Run gofmt on:\n%s\n' "$$unformatted"; exit 1; }

check: fmt-check vet test test-race

ARCH := $(if $(ARCH),$(ARCH),$(shell dpkg --print-architecture))
deb: all
	rm -rf deb
	mkdir -p deb/dimmy/usr/bin
	mkdir -p deb/dimmy/etc/dimmy
	mkdir -p deb/dimmy/etc/init.d
	mkdir -p deb/dimmy/usr/share/dimmy/defaults
	mkdir -p deb/dimmy/lib/systemd/system
	mkdir -p deb/dimmy/var/lib/dimmy
	mkdir deb/dimmy/DEBIAN
	cp deb.control deb/dimmy/DEBIAN/control
	sed -i'' "s/__version__/$(VERSION)/" deb/dimmy/DEBIAN/control
	sed -i'' "s/__arch__/$(ARCH)/" deb/dimmy/DEBIAN/control
	cat deb/dimmy/DEBIAN/control
	cp dimmy deb/dimmy/usr/bin
	cp dimmyd deb/dimmy/usr/bin
	install -m 755 system/dimmyd.init deb/dimmy/etc/init.d/dimmyd
	install -m 644 system/dimmyd.service deb/dimmy/lib/systemd/system
	install -m 755 system/dimmy.postinst deb/dimmy/DEBIAN/postinst
	install -m 755 system/dimmy.prerm deb/dimmy/DEBIAN/prerm
	install -m 755 system/dimmy.postrm deb/dimmy/DEBIAN/postrm
	printf '/etc/init.d/dimmyd\n' > deb/dimmy/DEBIAN/conffiles
	cp dimmyd.conf.yaml.example rules.conf.yaml.example dimmy.conf.example deb/dimmy/usr/share/dimmy/defaults/
	cp -R html/* deb/dimmy/usr/share/dimmy
	dpkg-deb -Zgzip --root-owner-group --build deb/dimmy
