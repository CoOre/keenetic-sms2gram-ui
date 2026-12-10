RELEASE_REPO ?= $(if $(GITHUB_REPOSITORY),$(GITHUB_REPOSITORY),CoOre/keenetic-sms2gram-ui)
CMD          := ./cmd/sms2gram-ui
BIN_NAME     := sms2gram-ui
DIST_DIR     := dist
VERSION      ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT       ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE         ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS      := -s -w \
                -X main.repo=$(RELEASE_REPO) -X main.version=$(VERSION) \
                -X main.commit=$(COMMIT) \
                -X main.date=$(DATE)
GOFLAGS      := -trimpath -ldflags '$(LDFLAGS)'
NPM_CACHE    ?= /tmp/ksbui-npmcache
INSTALLER    := $(DIST_DIR)/$(BIN_NAME)-installer-aarch64.tar.gz
ENTWARE_INSTALLER ?= https://bin.entware.net/aarch64-k3.10/installer/aarch64-installer.tar.gz

.PHONY: all build build-arm64 build-web web-install run test lint tidy clean installer package install changelog release

all: build

# Frontend: install deps (isolated cache to dodge root-owned ~/.npm) and build
# into web/dist, which the Go binary embeds.
web-install:
	cd web && npm ci

build-web:
	test -d web/node_modules || $(MAKE) web-install
	cd web && npm run build

build: build-web
	go build $(GOFLAGS) -o $(DIST_DIR)/$(BIN_NAME) $(CMD)

build-arm64: build-web
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
		go build $(GOFLAGS) -o $(DIST_DIR)/$(BIN_NAME)-linux-arm64 $(CMD)

# Go-only build, assuming web/dist is already built/committed.
build-go:
	go build $(GOFLAGS) -o $(DIST_DIR)/$(BIN_NAME) $(CMD)

run: build
	$(DIST_DIR)/$(BIN_NAME) --opt $(DIST_DIR)/dev-opt --listen http://127.0.0.1:9444

test: build-web
	go test ./...

lint: build-web
	golangci-lint run ./...

tidy:
	go mod tidy

clean:
	rm -rf $(DIST_DIR)

# Установочный архив: Entware + бинарник + хук установки (packaging/installer).
# KeeneticOS ставит его сам: opkg disk <диск>:/ <URL архива>.
installer: build-arm64
	$(MAKE) installer-prebuilt

installer-prebuilt:
	go run ./scripts/mkinstaller -entware $(ENTWARE_INSTALLER) \
		-bin $(DIST_DIR)/$(BIN_NAME)-linux-arm64 -version $(VERSION) -o $(INSTALLER)

package: build-arm64
	$(MAKE) package-prebuilt

package-prebuilt: installer-prebuilt
	mkdir -p $(DIST_DIR)/pkg/opt/bin
	mkdir -p $(DIST_DIR)/pkg/opt/etc/init.d
	cp $(DIST_DIR)/$(BIN_NAME)-linux-arm64 $(DIST_DIR)/pkg/opt/bin/$(BIN_NAME)
	cp packaging/entware/S99sms2gram-ui $(DIST_DIR)/pkg/opt/etc/init.d/S99sms2gram-ui
	chmod +x $(DIST_DIR)/pkg/opt/bin/$(BIN_NAME) $(DIST_DIR)/pkg/opt/etc/init.d/S99sms2gram-ui
	COPYFILE_DISABLE=1 tar -czf $(DIST_DIR)/$(BIN_NAME)_$(VERSION)_aarch64.tar.gz -C $(DIST_DIR)/pkg ./opt/bin/$(BIN_NAME) ./opt/etc/init.d/S99$(BIN_NAME)
	cd $(DIST_DIR) && shasum -a 256 $(BIN_NAME)_$(VERSION)_aarch64.tar.gz $(notdir $(INSTALLER)) > sha256sums.txt

# Установка на роутер через его HTTP API: компоненты, Entware, UI.
# Свежесобранный архив раздаётся роутеру с этой машины (нужен python3).
install: installer
	scripts/install.sh --file $(INSTALLER)

# CHANGELOG.md из Conventional Commits по тегам v*. NEXT=v0.1.7 — заголовок
# для коммитов после последнего тега (иначе «Не выпущено»).
changelog:
	scripts/changelog.sh full $(NEXT) > CHANGELOG.md.tmp && mv CHANGELOG.md.tmp CHANGELOG.md

# Релиз: CHANGELOG.md + коммит chore(release) + тег. Пуш — вручную:
#   make release V=v0.1.7 && git push origin main v0.1.7
release:
	@[ -n "$(V)" ] || { echo "usage: make release V=vX.Y.Z" >&2; exit 2; }
	@echo "$(V)" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$$' || { echo "V должен быть вида vX.Y.Z" >&2; exit 2; }
	@[ -z "$$(git status --porcelain --untracked-files=no)" ] || { echo "есть незакоммиченные изменения" >&2; exit 1; }
	@! git rev-parse -q --verify "refs/tags/$(V)" >/dev/null || { echo "тег $(V) уже есть" >&2; exit 1; }
	@last=$$(git describe --tags --abbrev=0 --match 'v*' 2>/dev/null); \
		[ -n "$$(git log --no-merges --format=%h $${last:+$$last..}HEAD | head -1)" ] || { echo "нет коммитов после $$last — выпускать нечего" >&2; exit 1; }
	scripts/changelog.sh full $(V) > CHANGELOG.md.tmp && mv CHANGELOG.md.tmp CHANGELOG.md
	git add CHANGELOG.md
	git commit -m "chore(release): $(V)"
	git tag -a $(V) -m $(V)
