SHELL := /bin/bash
.PHONY: app ui package source check-ui

app: ui
	@bash scripts/build-app.sh

package: ui
	@bash scripts/build-app.sh --package
	@bash scripts/source.sh

source:
	@bash scripts/source.sh

ui/node_modules/.bq-ready: ui/package.json ui/package-lock.json
	cd ui && npm ci --no-fund --no-audit
	@touch $@

ui: ui/node_modules/.bq-ready
	cd ui && npm run build

check-ui: ui/node_modules/.bq-ready
	cd ui && npm run check
