.DEFAULT_GOAL := help

PROJECT_NAME := ai-subscriptions

SERVER_DIR := server
WEB_DIR := web
WEB_DIST := $(WEB_DIR)/dist
EMBED_DIST := $(SERVER_DIR)/internal/webui/dist
BIN := $(SERVER_DIR)/bin/$(PROJECT_NAME)
DOCKER_DIR := deploy/docker
DOCKER_TARGETS := deploy image smoke up down restart status logs uninstall

.PHONY: $(DOCKER_TARGETS) build test run server-build web-build web-install clean help

$(DOCKER_TARGETS):
	@$(MAKE) -C $(DOCKER_DIR) $@

web-install: $(WEB_DIR)/node_modules ## Install web/ dependencies (npm ci)

$(WEB_DIR)/node_modules: $(WEB_DIR)/package.json $(WEB_DIR)/package-lock.json
	npm --prefix $(WEB_DIR) ci

web-build: web-install ## Build the SolidJS SPA into web/dist and stage it for go:embed
	npm --prefix $(WEB_DIR) run build
	@rm -rf $(EMBED_DIST)
	@mkdir -p $(EMBED_DIST)
	@cp -R $(WEB_DIST)/. $(EMBED_DIST)/
	@touch $(EMBED_DIST)/.gitkeep

server-build: ## Compile the Go server binary (expects staged web assets)
	cd $(SERVER_DIR) && go build -trimpath -o bin/$(PROJECT_NAME) ./cmd/server

build: web-build ## Build the single binary with the embedded frontend
	@$(MAKE) server-build
	@echo "built $(BIN)"

test: web-build ## Run both test suites (Go + vitest)
	cd $(SERVER_DIR) && go test ./...
	npm --prefix $(WEB_DIR) test

run: build ## Build and run the application on :3000
	@./$(BIN)

clean: ## Remove build artifacts (keeps the go:embed placeholder)
	@rm -rf $(SERVER_DIR)/bin $(WEB_DIST) $(EMBED_DIST)
	@mkdir -p $(EMBED_DIST) && touch $(EMBED_DIST)/.gitkeep

help: ## Show available commands
	@printf 'Usage: make [target]\n\nTargets:\n'
	@awk -F ':.*## ' '/^[a-zA-Z_-]+:.*## / && !seen[$$1]++ { printf "  %-15s %s\n", $$1, $$2 }' \
		$(MAKEFILE_LIST) $(DOCKER_DIR)/Makefile | sort
