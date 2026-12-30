BIN := chess-review
PREFIX := $(HOME)/.local/bin

.PHONY: build web engine test dev install uninstall

build: web
	go build -trimpath -ldflags="-s -w" -o $(BIN) .

web: web/node_modules
	cd web && npm run build

web/node_modules: web/package-lock.json
	cd web && npm ci
	touch $@

# Download the pinned Stockfish release into ~/.local/share/chess-review.
engine:
	./scripts/get-stockfish.sh

# The Go code embeds the built site, so it needs one to compile.
web/dist/index.html:
	$(MAKE) web

test: web/dist/index.html
	go vet ./...
	go test ./...

# Astro with live reload on :4321; needs the server running for /api.
dev: web/node_modules
	cd web && npm run dev

# Install the binary and a systemd user service, then (re)start it.
install: build
	install -Dm755 $(BIN) $(PREFIX)/$(BIN)
	install -Dm644 chess-review.service $(HOME)/.config/systemd/user/chess-review.service
	systemctl --user daemon-reload
	systemctl --user enable chess-review.service
	systemctl --user restart chess-review.service

uninstall:
	-systemctl --user disable --now chess-review.service
	rm -f $(PREFIX)/$(BIN) $(HOME)/.config/systemd/user/chess-review.service
	systemctl --user daemon-reload
