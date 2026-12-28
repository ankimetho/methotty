PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin

DATADIR ?= $(PREFIX)/share
DESKTOP = $(DESTDIR)$(DATADIR)/applications/methotty.desktop
ICON = $(DESTDIR)$(DATADIR)/icons/hicolor/scalable/apps/methotty.svg
VERSION ?= 0.1.0
DEB_DIR ?= dist

.PHONY: build test check bench install uninstall deb check-package clean

build:
	go build -o methotty ./cmd/methotty

test:
	go test ./...

check:
	@unformatted=$$(gofmt -l .) && { test -z "$$unformatted" || { echo "Run gofmt on: $$unformatted"; exit 1; }; }
	go vet ./...
	go test -race -cover ./...

bench:
	go test -run '^$$' -bench . -benchmem ./vt ./app

install: build
	install -Dm755 methotty "$(DESTDIR)$(BINDIR)/methotty"
	install -Dm644 packaging/methotty.desktop "$(DESKTOP)"
	install -Dm644 packaging/methotty.svg "$(ICON)"

uninstall:
	rm -f "$(DESTDIR)$(BINDIR)/methotty" "$(DESKTOP)" "$(ICON)"

deb:
	sh packaging/deb.sh "$(MAKE)" "$(VERSION)" "$(DEB_DIR)"

check-package:
	sh packaging/test.sh "$(MAKE)" "$(VERSION)"

clean:
	rm -f methotty dist/methotty_*.deb
