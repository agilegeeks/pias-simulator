# PIAS Simulator - SIMULATOR LOCAL · DATE SINTETICE
# Toate comenzile ruleaza in Docker; nu este necesar Go pe gazda.
SHELL := /bin/bash
.DEFAULT_GOAL := help

IMAGE        ?= pias-sim:dev
BB_IMAGE     ?= pias-blackbox:dev
DEVTOOLS     ?= pias-devtools:dev
GO_RUN        = docker run --rm -v $(CURDIR):/src -v pias-gomod:/go/pkg/mod -v pias-gocache:/root/.cache/go-build -w /src $(DEVTOOLS)

DEV   = docker compose -p pias -f deploy/compose.yaml -f deploy/compose.dev.yaml
TEST  = PIAS_SUBNET=172.31.241.0/24 PIAS_PUBLIC_URL=https://pias:8443 PIAS_ADMIN_URL=https://pias:9443 docker compose -p pias-test -f deploy/compose.yaml --profile test
DEMO  = PIAS_SUBNET=172.31.242.0/24 PIAS_PUBLIC_URL=https://pias:8443 PIAS_ADMIN_URL=https://pias:9443 docker compose -p pias-demo -f deploy/compose.yaml --profile test

COMMIT := f09d887f896aaa87285a9011eb87fd89a2cb3811

.PHONY: ctl help build devtools blackbox-image contracts-fetch contracts-verify matrix init up down smoke \
        test test-unit test-contract test-integration test-e2e test-web test-restart demo-mf clean-test web-build web-image

help: ## Afiseaza comenzile
	@grep -E '^[a-z0-9-]+:.*##' $(MAKEFILE_LIST) | sed 's/:.*##/ -/'

devtools: ## Imaginea de unelte Go (libxml2)
	docker build -q --target devtools -t $(DEVTOOLS) . >/dev/null

build: ## Construieste imaginea simulatorului
	docker build -q -t $(IMAGE) . >/dev/null

blackbox-image: ## Construieste clientul black-box Python
	docker build -q -t $(BB_IMAGE) tests/blackbox >/dev/null

contracts-fetch: ## SINGURUL pas care descarca surse publice; verifica apoi amprentele
	@command -v git >/dev/null || { echo "git lipseste"; exit 1; }
	@mkdir -p .local && { test -d .local/fetch/.git || git clone -q https://github.com/portal-pias/specificatii.git .local/fetch; } && \
	  git -C .local/fetch fetch -q origin && git -C .local/fetch checkout -q $(COMMIT) && \
	  for dir in wsdl xsd pdf; do mkdir -p contracts/sources/$$dir; cp -R .local/fetch/$$dir/. contracts/sources/$$dir/; done && \
	  cp .local/fetch/LICENSE contracts/sources/LICENSE
	@$(MAKE) --no-print-directory contracts-verify

contracts-verify: devtools ## Verifica SHA-256 si compileaza XSD, fara retea
	$(GO_RUN) go run ./cmd/pias-sim contracts verify --dir contracts --examples fixtures/mf

matrix: devtools ## Regenereaza contracts/compatibility.yaml (TESTED="MF01,MF02,..." marcheaza operatiile cu teste verzi)
	$(GO_RUN) sh -c 'go run ./cmd/pias-sim contracts matrix --dir contracts --tested "$(TESTED)" > contracts/compatibility.yaml'

init: build ## Genereaza PKI/secrete sintetice si exporta materialul de client in .local/pki
	$(DEV) run --rm --no-deps init-pki pki init
	@mkdir -p .local/pki && chmod 700 .local
	$(DEV) run --rm --no-deps -v $(CURDIR)/.local/pki:/out init-pki pki export --out /out
	@echo "Material client in .local/pki (ignorat de git)"

up: build ## Porneste simulatorul (127.0.0.1:8443 SOAP, :9443 admin si UI, :8090 agent card)
	$(DEV) up -d --wait serve worker card
	@echo "SIMULATOR LOCAL · DATE SINTETICE - https://localhost:8443 / https://localhost:9443"

ctl: ## Ruleaza piasctl pe stiva de dezvoltare, de ex. make ctl ARGS="status"
	$(DEV) run --rm --no-deps -v $(CURDIR)/.local/pki:/pki:ro -v $(CURDIR)/fixtures:/fx:ro --entrypoint piasctl serve --url https://serve:9443 --ca /pki/ca.pem --token-file /pki/admin_operator_token $(ARGS)

down: ## Opreste simulatorul (pastreaza datele); DELETE_DATA=1 sterge volumele
	$(DEV) down $(if $(DELETE_DATA),-v,)

smoke: blackbox-image build ## Verificare rapida pe o stiva izolata
	scripts/run-suite.sh smoke

test-unit: devtools ## Teste unitare Go (cu detectorul de curse)
	$(GO_RUN) sh -c 'go vet ./... && go test -race -count=1 $$(go list ./... | grep -v /cmd/)'

test-contract: blackbox-image build ## Teste de contract (T01-T04)
	scripts/run-suite.sh contract

web-build: ## Construieste interfata (React + TypeScript) in Docker si verifica tipurile
	docker build -q --target web -t pias-web-build:dev . >/dev/null

web-image: ## Imaginea Playwright (Chromium) pentru T26
	docker build -q -f web/Dockerfile.e2e -t pias-e2e:dev web >/dev/null

test-web: blackbox-image build web-image ## T26: Playwright ca viewer si operator
	scripts/test-web.sh

test-e2e: blackbox-image build web-image ## Teste end-to-end: black-box (fara T22) + Playwright (T25, T26)
	@rc=0; scripts/run-suite.sh e2e || rc=1; scripts/test-web.sh || rc=1; exit $$rc

test-integration: devtools ## Teste de integrare Go cu PostgreSQL efemer
	scripts/go-integration.sh

test-restart: blackbox-image build ## T22: repornire serviciu + redactare jurnale
	scripts/test-restart.sh

test: test-unit test-integration test-contract test-e2e test-restart ## Toate testele (inclusiv Playwright)

demo-mf: blackbox-image build ## Demonstratia MVP MF (neinteractiva, retea interna, volume noi)
	scripts/demo-mf.sh
