APP_NAME := netflow
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
DIST_DIR ?= dist
BIN_DIR := $(DIST_DIR)/bin
PACKAGE_DIR := $(DIST_DIR)/packages
GO ?= go
GOFLAGS ?=
BUILD_LDFLAGS ?= -s -w -X main.version=$(VERSION)
WEB_DIR := web
WEB_DIST := $(WEB_DIR)/dist

CMDS := center node client
LINUX_ARCH ?= amd64
WINDOWS_ARCH ?= amd64
DARWIN_ARCH ?= amd64

.PHONY: all build package web-build build-linux build-windows build-darwin package-linux package-windows package-darwin docker-images docker-node docker-push docker-save cluster-up cluster-test cluster-down clean test help

all: package

help:
	@echo "Targets:"
	@echo "  make build          Build center/node/client for linux, windows, and macOS"
	@echo "  make package        Build React web assets and package linux .tar.gz, windows .zip, and macOS .tar.gz"
	@echo "  make web-build      Build the React center frontend into web/dist"
	@echo "  make build-linux    Build linux binaries only"
	@echo "  make build-windows  Build windows binaries only"
	@echo "  make build-darwin   Build macOS binaries only"
	@echo "  make docker-images  Build local netflow-{node,center,client} Docker images"
	@echo "  make docker-node    Build local netflow-node Docker image only"
	@echo "  make docker-push    Build and push linux/amd64 + linux/arm64 multi-arch images to registry"
	@echo "  make docker-save    Export built Docker images as a compressed tarball for offline VPS load"
	@echo "  make cluster-up     Build Linux binaries and start Docker test cluster (Postgres+Redis+Center+2 Nodes)"
	@echo "  make cluster-test   Run Postgres, Redis, and full E2E tests against the Docker cluster"
	@echo "  make cluster-down   Stop and remove Docker test cluster and volumes"
	@echo "  make clean          Remove dist artifacts"
	@echo ""
	@echo "Variables:"
	@echo "  VERSION=dev         Override version metadata"
	@echo "  LINUX_ARCH=amd64    Override linux architecture"
	@echo "  WINDOWS_ARCH=amd64  Override windows architecture"
	@echo "  DARWIN_ARCH=amd64   Override macOS architecture"

test:
	$(GO) test ./...

web-build:
	npm --prefix $(WEB_DIR) install
	npm --prefix $(WEB_DIR) run build

build: build-linux build-windows build-darwin

package: package-linux package-windows package-darwin

build-linux:
	@mkdir -p $(BIN_DIR)/linux-$(LINUX_ARCH)
	@for cmd in $(CMDS); do \
		echo "building linux/$(LINUX_ARCH) $$cmd"; \
		CGO_ENABLED=0 GOOS=linux GOARCH=$(LINUX_ARCH) $(GO) build $(GOFLAGS) -ldflags "$(BUILD_LDFLAGS)" -o $(BIN_DIR)/linux-$(LINUX_ARCH)/$(APP_NAME)-$$cmd ./cmd/$$cmd; \
	done

build-windows:
	@mkdir -p $(BIN_DIR)/windows-$(WINDOWS_ARCH)
	@for cmd in $(CMDS); do \
		echo "building windows/$(WINDOWS_ARCH) $$cmd"; \
		CGO_ENABLED=0 GOOS=windows GOARCH=$(WINDOWS_ARCH) $(GO) build $(GOFLAGS) -ldflags "$(BUILD_LDFLAGS)" -o $(BIN_DIR)/windows-$(WINDOWS_ARCH)/$(APP_NAME)-$$cmd.exe ./cmd/$$cmd; \
	done

build-darwin:
	@mkdir -p $(BIN_DIR)/darwin-$(DARWIN_ARCH)
	@for cmd in $(CMDS); do \
		echo "building darwin/$(DARWIN_ARCH) $$cmd"; \
		CGO_ENABLED=0 GOOS=darwin GOARCH=$(DARWIN_ARCH) $(GO) build $(GOFLAGS) -ldflags "$(BUILD_LDFLAGS)" -o $(BIN_DIR)/darwin-$(DARWIN_ARCH)/$(APP_NAME)-$$cmd ./cmd/$$cmd; \
	done

package-linux: web-build build-linux
	@rm -rf $(BIN_DIR)/linux-$(LINUX_ARCH)/web
	@mkdir -p $(BIN_DIR)/linux-$(LINUX_ARCH)/web
	@cp -R $(WEB_DIST) $(BIN_DIR)/linux-$(LINUX_ARCH)/web/dist
	@cp config.yaml $(BIN_DIR)/linux-$(LINUX_ARCH)/config.yaml
	@mkdir -p $(PACKAGE_DIR)
	@tar -C $(BIN_DIR)/linux-$(LINUX_ARCH) -czf $(PACKAGE_DIR)/$(APP_NAME)-linux-$(LINUX_ARCH)-$(VERSION).tar.gz .
	@echo "created $(PACKAGE_DIR)/$(APP_NAME)-linux-$(LINUX_ARCH)-$(VERSION).tar.gz"

package-windows: web-build build-windows
	@rm -rf $(BIN_DIR)/windows-$(WINDOWS_ARCH)/web
	@mkdir -p $(BIN_DIR)/windows-$(WINDOWS_ARCH)/web
	@cp -R $(WEB_DIST) $(BIN_DIR)/windows-$(WINDOWS_ARCH)/web/dist
	@cp config.yaml $(BIN_DIR)/windows-$(WINDOWS_ARCH)/config.yaml
	@mkdir -p $(PACKAGE_DIR)
	@cd $(BIN_DIR)/windows-$(WINDOWS_ARCH) && zip -qr ../../packages/$(APP_NAME)-windows-$(WINDOWS_ARCH)-$(VERSION).zip .
	@echo "created $(PACKAGE_DIR)/$(APP_NAME)-windows-$(WINDOWS_ARCH)-$(VERSION).zip"

package-darwin: web-build build-darwin
	@rm -rf $(BIN_DIR)/darwin-$(DARWIN_ARCH)/web
	@mkdir -p $(BIN_DIR)/darwin-$(DARWIN_ARCH)/web
	@cp -R $(WEB_DIST) $(BIN_DIR)/darwin-$(DARWIN_ARCH)/web/dist
	@cp config.yaml $(BIN_DIR)/darwin-$(DARWIN_ARCH)/config.yaml
	@mkdir -p $(PACKAGE_DIR)
	@tar -C $(BIN_DIR)/darwin-$(DARWIN_ARCH) -czf $(PACKAGE_DIR)/$(APP_NAME)-darwin-$(DARWIN_ARCH)-$(VERSION).tar.gz .
	@echo "created $(PACKAGE_DIR)/$(APP_NAME)-darwin-$(DARWIN_ARCH)-$(VERSION).tar.gz"

clean:
	rm -rf $(DIST_DIR)

CLUSTER_ARCH ?= $(shell go env GOARCH)
CLUSTER_COMPOSE := docker compose -f docker/docker-compose.cluster.yml
DOCKER_REPO ?= crpi-bifis2sv3509lxlt.cn-shanghai.personal.cr.aliyuncs.com/mcaxe
DOCKER_TAG ?= latest
DOCKER_ARCH ?= $(shell go env GOARCH)
DOCKER_PLATFORMS ?= linux/amd64,linux/arm64

docker-bins-arch:
	@mkdir -p $(BIN_DIR)/linux-docker-$(ARCH)
	@for cmd in $(CMDS); do \
		echo "building linux/$(ARCH) $$cmd for docker image"; \
		CGO_ENABLED=0 GOOS=linux GOARCH=$(ARCH) $(GO) build $(GOFLAGS) -ldflags "$(BUILD_LDFLAGS)" -o $(BIN_DIR)/linux-docker-$(ARCH)/$(APP_NAME)-$$cmd ./cmd/$$cmd; \
	done

docker-bins:
	@$(MAKE) --no-print-directory docker-bins-arch ARCH=$(DOCKER_ARCH)

docker-bins-multi:
	@$(MAKE) --no-print-directory docker-bins-arch ARCH=amd64
	@$(MAKE) --no-print-directory docker-bins-arch ARCH=arm64

docker-node: docker-bins
	docker build --platform linux/$(DOCKER_ARCH) -f docker/Dockerfile.node -t $(DOCKER_REPO)/netflow-node:$(DOCKER_TAG) .

docker-images: docker-bins
	docker build --platform linux/$(DOCKER_ARCH) -f docker/Dockerfile.node -t $(DOCKER_REPO)/netflow-node:$(DOCKER_TAG) .
	docker build --platform linux/$(DOCKER_ARCH) -f docker/Dockerfile.center -t $(DOCKER_REPO)/netflow-center:$(DOCKER_TAG) .
	docker build --platform linux/$(DOCKER_ARCH) -f docker/Dockerfile.client -t $(DOCKER_REPO)/netflow-client:$(DOCKER_TAG) .

docker-push: docker-bins-multi
	docker buildx build --platform $(DOCKER_PLATFORMS) --provenance=false --sbom=false -f docker/Dockerfile.node -t $(DOCKER_REPO)/netflow-node:$(DOCKER_TAG) --push .
	docker buildx build --platform $(DOCKER_PLATFORMS) --provenance=false --sbom=false -f docker/Dockerfile.center -t $(DOCKER_REPO)/netflow-center:$(DOCKER_TAG) --push .
	docker buildx build --platform $(DOCKER_PLATFORMS) --provenance=false --sbom=false -f docker/Dockerfile.client -t $(DOCKER_REPO)/netflow-client:$(DOCKER_TAG) --push .

docker-save: docker-images
	@mkdir -p $(DIST_DIR)/images
	docker save $(DOCKER_REPO)/netflow-node:$(DOCKER_TAG) $(DOCKER_REPO)/netflow-center:$(DOCKER_TAG) $(DOCKER_REPO)/netflow-client:$(DOCKER_TAG) | gzip > $(DIST_DIR)/images/netflow-images-$(DOCKER_ARCH)-$(DOCKER_TAG).tar.gz
	@echo "created $(DIST_DIR)/images/netflow-images-$(DOCKER_ARCH)-$(DOCKER_TAG).tar.gz"

cluster-up:
	@mkdir -p $(BIN_DIR)/linux-cluster
	@for cmd in $(CMDS); do \
		echo "building linux/$(CLUSTER_ARCH) $$cmd for docker cluster"; \
		CGO_ENABLED=0 GOOS=linux GOARCH=$(CLUSTER_ARCH) $(GO) build $(GOFLAGS) -ldflags "$(BUILD_LDFLAGS)" -o $(BIN_DIR)/linux-cluster/$(APP_NAME)-$$cmd ./cmd/$$cmd; \
	done
	$(CLUSTER_COMPOSE) up -d --build

cluster-test:
	NETFLOW_TEST_DSN="postgres://netflow:cluster-db-password@127.0.0.1:15432/netflow?sslmode=disable" \
	NETFLOW_TEST_REDIS_ADDR="127.0.0.1:16379" \
	NETFLOW_E2E_CENTER="http://127.0.0.1:18080" \
	NETFLOW_E2E_NODE1_METRICS="http://127.0.0.1:19101/metrics" \
	$(GO) test -v -count=1 -timeout 120s ./pkg/store ./pkg/cache ./test/e2e

cluster-down:
	$(CLUSTER_COMPOSE) down -v
