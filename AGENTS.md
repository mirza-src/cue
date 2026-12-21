# cue

Voice + screenshot feedback capture pipeline that turns spoken app feedback into triaged GitHub issues, isolated worktree fixes, and draft PRs.

## Architecture

- `docs/api.md` — Canonical HTTP API contract shared across server, Android app, and desktop capture script.
- `server/` — Zero-dependency pure-Go daemon and CLI (`CGO_ENABLED=0`, stdlib only). Ingests captures, transcribes audio, triages with configurable multimodal LLM endpoints, creates privacy-safe GitHub issues, runs configurable coding agents in isolated git worktrees outside synced source trees, verifies changes, and opens draft PRs.
- `android/` — Native Kotlin Android assistant overlay app supporting both Mode A (`VoiceInteractionService` digital assistant) and Mode B (`QuickCaptureActivity` + `AccessibilityService` direct trigger), with Opus/OGG recording, energy VAD auto-stop, WebP screenshot compression, and offline-resilient `WorkManager` uploads.
- `nix/` — NixOS service module exposing `services.cue` behind a reverse proxy.
- `desktop/` — Shell hotkey capture script (`cue-capture.sh`) posting to the same ingest API.
- `flake.nix` — Reproducible Go package build, NixOS module export, and Android/Go dev shell.

## Build & Test

- Go server: `cd server && go test -race -v ./... && go build ./cmd/cue`
- Nix package: `nix build .#cue`
- Android app (inside Nix dev shell): `nix develop --command bash -c 'cd android && ./gradlew testDebugUnitTest assembleDebug'`

## Conventions

- **Vendor-agnostic design:** Keep LLM, transcription, issue tracker, and coding-agent integrations behind clean interfaces with configurable backends (`agy`, `claude`, `opencode`, or generic `command`). Avoid hardcoding vendor names, model IDs, or user-specific absolute paths in code, specs, or committed examples.
- **Privacy invariant:** Never upload raw screenshots or audio files to public issue trackers. Store raw assets locally in the daemon's data directory and pass local file paths to the coding agent; issue bodies contain text plus optional private tailnet URLs.
- **Worktree isolation:** Never run automated coding agents directly inside a user's live/synced checkout. Always clone into `<data_dir>/worktrees/<project>/<capture-id>` on a fresh branch.
- **Git commits:** Use short, single-line Conventional Commits (e.g., `feat(server): add ingest api`). Omit multi-line commit bodies and AI attribution trailers.
