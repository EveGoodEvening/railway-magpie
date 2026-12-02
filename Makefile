SHELL := /bin/sh
GO ?= go
GOFMT ?= gofmt
APP_IMAGE ?= railway-magpie:local
FIXTURE_IMAGE ?= railway-magpie-fixture:local
BUILDKIT_IMAGE := moby/buildkit@sha256:c5f8862f52499773af85bc07695b2379ef08e8002352b0df2c4864c91d78dabe
MAGPIE := ghcr.io/yetone/magpie@sha256:d1075aea0215edde4518cda4ffde86da5dc8468f97d0a1c4ec85f1554d626620
BUILDER := golang:1.26.8-bookworm@sha256:dc9ad6c05acc7a88e5b71bde60a5fe3bd4b9f0db209011711b464107438a8107
export GOTOOLCHAIN := local
export CGO_ENABLED := 0
export GOMAXPROCS := 2
export APP_IMAGE FIXTURE_IMAGE

.DEFAULT_GOAL := verify
.PHONY: verify lint build test integration toolchain
.NOTPARALLEL:

verify:
	$(MAKE) lint
	$(MAKE) build
	$(MAKE) test
	$(MAKE) integration

toolchain:
	@test "$$($(GO) env GOVERSION)" = go1.26.8 || { printf '%s\n' 'Go 1.26.8 is required on PATH (GOTOOLCHAIN=local).'; exit 1; }

# Use a private, memory-capped worker with one concurrent build task. The
# daemon (not this shell) runs its build processes inside the worker cgroup.
define worker
set -eu; tmp=$$(mktemp -d); bx=railway-magpie-$$(printf '%s' "$${tmp##*.}" | tr '[:upper:]' '[:lower:]'); \
trap 'docker buildx rm "$$bx" >/dev/null 2>&1 || :; rm -rf "$$tmp"' EXIT; \
trap 'exit 1' HUP INT TERM; \
printf '[worker.oci]\n  max-parallelism = 1\n' > "$$tmp/buildkitd.toml"; \
docker buildx create --name "$$bx" --driver docker-container \
  --driver-opt image=$(BUILDKIT_IMAGE),memory=1536m,memory-swap=1536m \
  --buildkitd-config "$$tmp/buildkitd.toml" >/dev/null; \
docker buildx inspect "$$bx" --bootstrap >/dev/null; \
wk=buildx_buildkit_$${bx}0; \
test "$$(docker inspect --format '{{.HostConfig.Memory}} {{.HostConfig.MemorySwap}}' "$$wk")" = '1610612736 1610612736'; \
docker exec "$$wk" grep -Eq '^ *max-parallelism *= *1$$' /etc/buildkit/buildkitd.toml; \
printf '%s\n' 'BuildKit worker: 1536 MiB memory, no swap, one build task';
endef

lint: toolchain
	@test -z "$$($(GOFMT) -l cmd internal tests)" || { $(GOFMT) -l cmd internal tests; exit 1; }
	$(GO) vet -p=1 -tags=integration ./cmd/railway-magpie ./internal/runtime ./tests/contract ./tests/fixture
	@$(worker) docker buildx build --builder "$$bx" --check .

build: toolchain
	@set -eu; tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	  GOOS=linux GOARCH=amd64 $(GO) build -p=1 -trimpath -o "$$tmp/amd64" ./cmd/railway-magpie; \
	  GOOS=linux GOARCH=arm64 $(GO) build -p=1 -trimpath -o "$$tmp/arm64" ./cmd/railway-magpie; \
	  printf '%s\n' 'Wrapper compiled for linux/amd64 and linux/arm64'
	@set -eu; for ref in '$(MAGPIE)' '$(BUILDER)'; do \
	  got=$$(docker buildx imagetools inspect "$$ref" --format '{{.Manifest.Digest}}'); \
	  test "$$got" = "$${ref##*@}"; printf 'Verified OCI index %s\n' "$$got"; \
	done
	@$(worker) \
	  docker buildx build --builder "$$bx" --load --tag "$(APP_IMAGE)" .; \
	  docker buildx build --builder "$$bx" --load --tag "$(FIXTURE_IMAGE)" --file tests/fixture/Dockerfile .; \
	  docker image inspect --format '{{.Id}} {{.Os}}/{{.Architecture}}' "$(APP_IMAGE)" "$(FIXTURE_IMAGE)"

test: toolchain
	$(GO) test -count=1 -p=1 ./cmd/railway-magpie ./internal/runtime

integration: toolchain
	$(GO) test -tags=integration -count=1 -p=1 ./tests/contract
