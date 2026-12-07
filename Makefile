# Go is not required on the host: test and lint run inside the official image.
GO_IMAGE ?= golang:1.27
DOCKER_GO = docker run --rm -u "$$(id -u):$$(id -g)" -e HOME=/tmp -e GOCACHE=/tmp/gocache \
	-v "$(CURDIR)":/src -w /src $(GO_IMAGE)

GOVULNCHECK_VERSION ?= v1.10.0
TRIVY_IMAGE ?= aquasec/trivy:0.77.0
FUZZTIME ?= 30s
FUZZ_TARGETS = FuzzClean:./internal/storage/repopath FuzzParseIdea:./internal/domain FuzzStructured:./internal/domain FuzzRender:./internal/markdown FuzzParseQuery:./internal/store FuzzDiff:./internal/textdiff FuzzReadZip:./internal/service FuzzImportBundle:./internal/storage/gitrepo

.PHONY: test vet fmt build up pull down logs demo demo-down icons vuln scan fuzz

test:
	$(DOCKER_GO) go test -race -count=1 ./...

vet:
	$(DOCKER_GO) sh -c 'test -z "$$(gofmt -l .)" && go vet ./...'

fmt:
	$(DOCKER_GO) gofmt -w .

# Known vulnerabilities in the dependencies and the standard library.
vuln:
	$(DOCKER_GO) go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

# Vulnerabilities in the container image (HIGH and CRITICAL with a fix).
scan: build
	docker run --rm -v /var/run/docker.sock:/var/run/docker.sock $(TRIVY_IMAGE) image \
		--severity HIGH,CRITICAL --ignore-unfixed --exit-code 1 ghcr.io/jmatthiesen81/gopensieve:1

# Every fuzz target for FUZZTIME (docs/en/roadmap.md, phase 6).
fuzz:
	@for t in $(FUZZ_TARGETS); do \
		name=$$(echo $$t | cut -d: -f1); pkg=$$(echo $$t | cut -d: -f2); \
		echo "== $$name"; \
		$(DOCKER_GO) go test -run '^$$' -fuzz "^$$name\$$" -fuzztime $(FUZZTIME) "$$pkg" || exit 1; \
	done

build:
	docker compose build gopensieve

up:
	mkdir -p volumes/gopensieve
	docker compose up -d --build gopensieve

# Run the published image from ghcr.io instead of building from source.
pull:
	mkdir -p volumes/gopensieve
	docker compose up -d gopensieve

down:
	docker compose down

logs:
	docker compose logs -f gopensieve

# Web interface with sample data on http://localhost:8081 (built from source).
demo:
	docker compose --profile demo up -d --build gopensieve-demo
	@echo "Demo: http://localhost:$${GOPENSIEVE_DEMO_PORT:-8081}"

demo-down:
	docker compose --profile demo down

# Regenerate web icons from assets/brand (requires ImageMagick 7).
icons:
	./scripts/icons.sh
