.DEFAULT_GOAL := help
.PHONY: help apk install test dev server clean

help: ## Show available targets
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-10s %s\n", $$1, $$2}'

apk: ## Build release APK to dist/cue.apk
ifdef IN_NIX_SHELL
	cd android && ./gradlew assembleRelease
	mkdir -p dist
	cp android/app/build/outputs/apk/release/app-release.apk dist/cue.apk
	ls -lh dist/cue.apk
else
	nix run .#apk
endif

install: ## Build (unless SKIP_BUILD=1 and dist/cue.apk exists) and install APK via adb
ifdef IN_NIX_SHELL
	@if [ "$${SKIP_BUILD:-}" != "1" ] || [ ! -f dist/cue.apk ]; then \
		$(MAKE) apk; \
	fi
	adb install -r dist/cue.apk
else
	nix run .#install
endif

test: ## Run Android unit tests and Go server tests
ifdef IN_NIX_SHELL
	cd android && ./gradlew testDebugUnitTest
	cd server && go test ./...
else
	nix run .#test
endif

dev: ## Install debug APK and launch MainActivity
ifdef IN_NIX_SHELL
	cd android && ./gradlew installDebug
	adb shell am start -n dev.mirza.cue/.ui.MainActivity
else
	nix run .#dev
endif

server: ## Build Go server binary
ifdef IN_NIX_SHELL
	cd server && go build -o ../bin/cue ./cmd/cue
else
	nix build .#cue
endif

clean: ## Remove build artifacts
	rm -rf dist bin android/app/build android/build
