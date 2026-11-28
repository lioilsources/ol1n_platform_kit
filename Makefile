# Targets match TerraReality and MegaJob (gen, gen-check, test, lint).
.PHONY: help gen gen-check test lint

help: ## List targets
	@grep -E '^[a-z-]+:.*##' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "%-10s %s\n", $$1, $$2}'

gen: ## Regenerate sqlc code
	sqlc generate

GEN := ':(glob)**/internal/*q/**'

gen-check: gen ## Fail if generated code is out of date (changed or untracked)
	@test -z "$$(git status --porcelain -- $(GEN))" || { git status --short -- $(GEN); exit 1; }

test: ## Unit tests; integration tests need TEST_DATABASE_URL
	go test -race ./...

lint: ## go vet + staticcheck
	go vet ./...
	go tool staticcheck ./...
