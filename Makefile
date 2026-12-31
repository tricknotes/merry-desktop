# Run inside the builder container:
#   docker compose run --rm builder make <target>
# The targets also work on any machine with Go and Node.js, which is what CI does.

APP := merry-desktop
VERSION := $(shell cat VERSION)
VERSION_FLAG := -X github.com/tricknotes/merry-desktop/internal/appinfo.Version=$(VERSION)
# Puts the commit into the build where git works. In the builder it does not for
# a git worktree, whose repository is outside the mounted folder.
VCS_FLAG := -buildvcs=$(if $(shell git status --porcelain -uno >/dev/null 2>&1 && echo ok),true,false)
WINDOWS_ENV := GOOS=windows GOARCH=amd64
WINDOWS_LDFLAGS := -w -s -H windowsgui $(VERSION_FLAG)
GO_DIRS := cmd internal frontend
# The engine-agent runs inside the engine VM and is embedded into the app.
AGENT := internal/vm/wsl/assets/engine-agent

.PHONY: all build merry winres package package-macos test test-engine lint frontend agent dev tidy clean

all: lint test build

frontend:
	cd frontend && npm ci && npm run build

# Embedded gzip-compressed; the distro unpacks it with BusyBox gunzip.
agent:
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-w -s" -o $(AGENT) ./cmd/engine-agent
	gzip -9 -n -f $(AGENT)

# Unit tests run on Linux (inside the builder). The app itself (cmd/merry-desktop)
# is only built for Windows: the Linux build of Wails needs GTK, which the builder lacks.
test: frontend agent
	go test -race ./internal/... ./cmd/engine-agent/
	go vet ./cmd/merry-dev/ ./cmd/merry/
	go test ./cmd/merry-dev/ ./cmd/merry/
	$(WINDOWS_ENV) go vet ./...

# Tests against the Docker Engine of this machine. They only touch what they create.
test-engine: agent
	MERRY_TEST_ENGINE=1 go test -count=1 -run TestEngine ./internal/inventory/ ./internal/host/

lint:
	shellcheck --shell=sh scripts/phase0/wsl2/*.sh internal/vm/wsl/assets/*.sh build/package/*.sh build/package/*/*.sh
	@unformatted="$$(gofmt -l $(GO_DIRS))"; \
	if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi

# The merry command: the main window in a browser, status and clean.
merry: frontend agent
	go build $(VCS_FLAG) -trimpath -ldflags="$(VERSION_FLAG)" -o bin/merry ./cmd/merry

# The icon, the version and the manifest of the exe. go build picks the .syso up.
winres:
	go run github.com/tc-hib/go-winres@v0.3.3 make --in build/package/windows/winres.json --arch amd64 \
		--product-version $(VERSION) --file-version $(firstword $(subst -, ,$(VERSION))) --out cmd/$(APP)/rsrc

build: frontend agent dev merry winres
	$(WINDOWS_ENV) go build $(VCS_FLAG) -tags production -trimpath -ldflags="$(WINDOWS_LDFLAGS)" \
		-o bin/$(APP).exe ./cmd/$(APP)
	$(WINDOWS_ENV) CGO_ENABLED=0 go build $(VCS_FLAG) -trimpath -ldflags="-w -s $(VERSION_FLAG)" -o bin/merry.exe ./cmd/merry

# The development CLI runs inside WSL (Linux) and drives the VM through wsl.exe.
dev: agent frontend
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -o bin/merry-dev ./cmd/merry-dev

# What is released (into dist/). The Windows installer needs makensis.
package:
	build/package/windows/package.sh $(VERSION) dist
	build/package/cli.sh $(VERSION) dist

# On macOS only.
package-macos: frontend agent
	build/package/macos/package.sh $(VERSION) dist

tidy: agent
	$(WINDOWS_ENV) go mod tidy

clean:
	rm -rf bin frontend/dist internal/vm/wsl/assets/engine-agent.gz
