# SAMADHAN — canonical command surface
# Every command run by humans or AI goes through this Makefile.
# Ad-hoc shell commands in PRs are rejected at review.
#
# Tool prerequisites: docker, go, python3, node/npm, go-jsonschema,
# datamodel-code-generator, sqlc, openapi-typescript. Run `make check-tools` to verify.

.DEFAULT_GOAL := help
SHELL := /bin/bash

ifneq (,$(wildcard .env))
    include .env
    export
endif

.PHONY: help up down logs reset seed \
        codegen codegen-go codegen-py codegen-ts codegen-sql \
        validate lint test build clean check-tools \
        m6-redact m7-rag-reindex pull-base-images

IMAGE_PULL_RETRIES ?= 10
BASE_IMAGES := \
	postgres:16-alpine \
	apache/kafka:3.9.2 \
	redis:7-alpine \
	qdrant/qdrant:v1.11.0 \
	minio/minio:RELEASE.2024-10-13T13-34-11Z \
	clamav/clamav:1.4 \
	dexidp/dex:v2.41.1 \
	axllent/mailpit:v1.20 \
	golang:1.25-alpine \
	python:3.12-slim \
	node:20-alpine \
	gcr.io/distroless/static-debian12:nonroot

# -----------------------------------------------------------------------------
# Stack lifecycle
# -----------------------------------------------------------------------------
up: pull-base-images ## Start all services in background (waits until healthy)
	docker compose up -d --build --wait

down: ## Stop all services (keeps volumes)
	docker compose down

logs: ## Tail logs from all services
	docker compose logs -f --tail=100

reset: ## Wipe volumes, recreate stack, re-seed (DESTRUCTIVE for local data)
	docker compose down -v
	$(MAKE) pull-base-images
	docker compose up -d --build --wait
	$(MAKE) seed

# -----------------------------------------------------------------------------
# Data
# -----------------------------------------------------------------------------
seed: ## Load seed data (customers, txns, RBI circulars, demo tickets)
	./seed/run.sh

demo: ## Inject 20 demo complaints through the live pipeline (after `make up && make seed`)
	./seed/demo_tickets.sh

demo-stage: ## Fast-forward demo tickets to a populated state (assign/resolve/presence/Annexure/RBI CMS)
	./seed/demo_stage.sh

demo-full: ## One-shot fully-populated demo: wipe + inject + stage (after `make up && make seed`)
	DEMO_TICKETS=12 $(MAKE) --no-print-directory redemo
	./seed/demo_stage.sh

demo-trends: ## (Re)generate the Trends page root-cause narratives via ai-service (idempotent)
	./seed/demo_trends.sh

# -----------------------------------------------------------------------------
# Codegen (contracts/ -> generated code; NEVER hand-edit generated files)
# -----------------------------------------------------------------------------
codegen: codegen-go codegen-py codegen-ts codegen-sql ## Regenerate all generated types

codegen-go:
	go-jsonschema -p events -o backend/internal/contracts/events.gen.go contracts/kafka/*.schema.json

codegen-py:
	datamodel-codegen --input contracts/kafka --output ai-service/app/contracts/events.py --output-model-type pydantic_v2.BaseModel
	datamodel-codegen --input contracts/openapi/ai-service.v1.yaml --output ai-service/app/contracts/api.py --output-model-type pydantic_v2.BaseModel

codegen-ts:
	cd frontend && npx --yes openapi-typescript ../contracts/openapi/ai-service.v1.yaml -o src/contracts/api.d.ts

codegen-sql:
	cd backend && sqlc generate

# -----------------------------------------------------------------------------
# Quality
# -----------------------------------------------------------------------------
pull-base-images: ## Pre-pull external base images one at a time with retries
	@set -e; \
	for img in $(BASE_IMAGES); do \
		echo "==> pulling $$img"; \
		tries=1; \
		until docker pull "$$img"; do \
			if [[ $$tries -ge $(IMAGE_PULL_RETRIES) ]]; then \
				echo "failed: $$img"; \
				exit 1; \
			fi; \
			tries=$$((tries + 1)); \
			echo "retry $$tries/$(IMAGE_PULL_RETRIES) for $$img"; \
			sleep 5; \
		done; \
	done

validate: ## Validate contracts (JSON parse + DDL apply + enum cross-check)
	./ops/validate-contracts.sh

lint: ## Run all linters
	cd backend && golangci-lint run ./...
	cd ai-service && ruff check . && mypy app
	cd frontend && npm run lint

test: ## Run all tests (uses testcontainers — Docker must be running)
	cd backend && go test ./...
	cd ai-service && pytest -q
	cd frontend && npm test --silent

build: ## Build all Docker images
	docker compose build

# -----------------------------------------------------------------------------
# M6 — DPDP erasure (Ops Spec §11.3)
# -----------------------------------------------------------------------------
m6-redact: ## Run the DPDP redaction sweep (LEGAL_HOLD_DAYS overrides the hold)
	docker compose --profile redaction run --rm --build redaction-job

# -----------------------------------------------------------------------------
# M7 — RAG corpus (re)indexer (Master Plan §5)
# -----------------------------------------------------------------------------
m7-rag-reindex: ## Chunk + embed RBI circulars and SOPs; upsert into Qdrant
	docker exec samadhan-ai-service python -m app.rag.indexer

# -----------------------------------------------------------------------------
# M18 — Notification dispatcher (Ops Spec §6, §11.2)
# -----------------------------------------------------------------------------
m18-outbox: ## Show the 10 most recent outbound_messages rows (auto + HITL)
	docker exec samadhan-postgres psql -U $${POSTGRES_USER:-samadhan} -d $${POSTGRES_DB:-samadhan} -c \
		"SELECT om.status, om.channel, om.auto_sent, om.sent_by, \
		        om.external_message_id, om.sent_at, om.error_code, t.ticket_no \
		   FROM outbound_messages om JOIN tickets t ON t.id = om.ticket_id \
		  ORDER BY om.queued_at DESC LIMIT 10;"

m18-dispatcher-logs: ## Tail notification-dispatcher logs
	docker logs -f samadhan-notification-dispatcher

m18-mailpit: ## Open the Mailpit inbox in the default browser
	@echo "Mailpit UI:  http://localhost:$${MAILPIT_UI_HOST_PORT:-8025}"
	@command -v xdg-open >/dev/null && xdg-open "http://localhost:$${MAILPIT_UI_HOST_PORT:-8025}" >/dev/null 2>&1 || true

# -----------------------------------------------------------------------------
# Dev convenience
# -----------------------------------------------------------------------------
wipe-tickets: ## Drop all DB data + Qdrant index + re-seed (keeps services running)
	@docker exec samadhan-postgres psql -U $${POSTGRES_USER:-samadhan} -d $${POSTGRES_DB:-samadhan} \
		-c "DROP SCHEMA public CASCADE; CREATE SCHEMA public; GRANT ALL ON SCHEMA public TO public;" >/dev/null
	@$(MAKE) --no-print-directory seed >/dev/null
	@curl -s -X DELETE http://localhost:6333/collections/ticket_intent_vectors >/dev/null
	@docker restart samadhan-ai-service >/dev/null
	@docker exec samadhan-postgres psql -U $${POSTGRES_USER:-samadhan} -d $${POSTGRES_DB:-samadhan} \
		-tAc "SELECT 'wiped. tickets=' || COUNT(*) FROM tickets;"

redemo: wipe-tickets demo ## wipe-tickets + make demo (one-shot reset to a fresh 20-ticket state)

# -----------------------------------------------------------------------------
# M20 — Ingestion breadth (branch / twitter / spam)
# -----------------------------------------------------------------------------
m20-shadow: ## Show recent complaints_shadow drops grouped by reason
	docker exec samadhan-postgres psql -U $${POSTGRES_USER:-samadhan} -d $${POSTGRES_DB:-samadhan} -c \
		"SELECT channel, reason, count(*) FROM complaints_shadow \
		  WHERE received_at > NOW() - INTERVAL '10 minutes' \
		  GROUP BY channel, reason ORDER BY count DESC;"

# -----------------------------------------------------------------------------
# P1b — Attachment policy (clamd + MinIO + shared helper)
# -----------------------------------------------------------------------------
p1b-clamav-logs: ## Tail clamav logs (signature load + scan summaries)
	docker logs -f samadhan-clamav

p1b-clamav-ping: ## Verify clamd is accepting INSTREAM
	docker exec samadhan-clamav clamdscan --ping 1 && echo "clamd: OK"

p1b-shadow: ## Show recent attachment_rejected drops with subreason breakdown
	docker exec samadhan-postgres psql -U $${POSTGRES_USER:-samadhan} -d $${POSTGRES_DB:-samadhan} -c \
		"SELECT channel, payload->>'subreason' AS subreason, count(*) \
		   FROM complaints_shadow \
		  WHERE reason='attachment_rejected' \
		    AND received_at > NOW() - INTERVAL '30 minutes' \
		  GROUP BY 1,2 ORDER BY count DESC;"

p1b-objects: ## List recent MinIO attachment objects (excludes _staging)
	docker exec samadhan-minio mc alias set local http://localhost:9000 \
		"$${MINIO_ACCESS_KEY:-samadhan}" "$${MINIO_SECRET_KEY:-samadhan_dev_secret}" >/dev/null 2>&1 || true
	docker exec samadhan-minio mc ls --recursive "local/$${MINIO_BUCKET:-samadhan}/attachments/" 2>/dev/null \
		| grep -v "/_staging/" | tail -20

# -----------------------------------------------------------------------------
# Misc
# -----------------------------------------------------------------------------
check-tools: ## Verify required CLI tools are installed
	@command -v docker >/dev/null || { echo "missing: docker"; exit 1; }
	@command -v go >/dev/null || { echo "missing: go"; exit 1; }
	@command -v go-jsonschema >/dev/null || { echo "missing: go-jsonschema (go install github.com/omissis/go-jsonschema/cmd/go-jsonschema@latest)"; exit 1; }
	@command -v datamodel-codegen >/dev/null || { echo "missing: datamodel-codegen (pip install datamodel-code-generator)"; exit 1; }
	@command -v sqlc >/dev/null || { echo "missing: sqlc (https://docs.sqlc.dev/en/stable/overview/install.html)"; exit 1; }
	@command -v npx >/dev/null || { echo "missing: npx (install Node.js 20+)"; exit 1; }
	@command -v ruff >/dev/null || { echo "missing: ruff (pip install ruff)"; exit 1; }
	@command -v golangci-lint >/dev/null || { echo "missing: golangci-lint (https://golangci-lint.run/welcome/install/)"; exit 1; }
	@echo "ok — all tools present"

clean: ## Remove generated artifacts
	rm -f backend/internal/contracts/events.gen.go
	rm -f ai-service/app/contracts/events.py ai-service/app/contracts/api.py
	rm -f frontend/src/contracts/api.d.ts
	rm -rf backend/internal/db/sqlc.gen

help: ## Show this help
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST) | sort
