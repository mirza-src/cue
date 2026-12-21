# cue

Voice + screenshot feedback capture pipeline that turns spoken feedback into triaged GitHub issues, isolated git worktree fixes, and draft PRs.

## Architecture

```text
  Android (Mode A / Mode B)      Desktop hotkey          CLI
  [Opus/OGG + WebP + metadata]   [cue-capture.sh]        [cue ...]
              |                         |                    |
              +-------------------------+--------------------+
                                        |
                         POST /api/v1/ingest (multipart)
                         (via Tailscale / Caddy proxy)
                                        |
                                        v
                            +-----------------------+
                            |      cue daemon       |
                            |  (pure Go, file store)  |
                            +-----------------------+
                               |        |        |
          1. Transcribe audio -+        |        +- Local assets (private)
             (whisper-cpp / API)        |           <data_dir>/captures/<id>/
                                        v
                          2. Triage (multimodal LLM)
                                        |
                          3. Create privacy-safe issue
                             (text + optional tailnet link)
                                        |
                          4. Clone into isolated worktree
                             <data_dir>/worktrees/<project>/<id>
                                        |
                          5. Run coding agent + verify
                             (agy / claude / opencode / command)
                                        |
                          6. Open draft PR on GitHub
```

See [docs/api.md](docs/api.md) for the canonical HTTP API contract.

## Go Server Quickstart

Requires Go (or `nix develop`). The server is pure Go with zero external Go dependencies (`CGO_ENABLED=0`).

```bash
cd server
go test -race -v ./...
go build -o cue ./cmd/cue
./cue serve --config /path/to/config.json
```

Verify it is running:

```bash
curl -s http://127.0.0.1:8787/health
```

## NixOS Module (`legion`)

Import `cue.nixosModules.default` from your flake and enable `services.cue`. When `services.reverse-proxy` is present in the host configuration, `cue` automatically registers its route (default `/cue`, `strip = true`) forwarding to `127.0.0.1:<port>`.

```nix
{
  inputs.cue.url = "github:<owner>/cue";
  # ...
  services.cue = {
    enable = true;
    port = 8787;
    route = "/cue";
    dataDir = "/var/lib/cue";
    environmentFile = "/var/lib/cue/secrets.env";

    settings = {
      public_base_url = "https://<host>.<tailnet>/cue";
      auth = {
        bearer_token_env = "CUE_BEARER_TOKEN";
      };
      transcribe = {
        backend = "whisper-cli"; # or "llm-api", "command"
        whisper_model = "/var/lib/cue/models/ggml-small.bin";
      };
      agent = {
        kind = "agy"; # or "claude", "opencode", "command"
      };
      github = {
        enabled = true;
      };
      projects = [
        {
          id = "vitalis";
          name = "Vitalis";
          github_repo = "<owner>/vitalis";
          repo_path = "<src-dir>/vitalis";
          packages = [ "dev.vitalis.app" ];
          url_patterns = [ "vitalis" ];
          autonomy = "triage"; # "auto-pr" | "triage" | "issue-only"
          verify_cmd = "npm run verify";
        }
        {
          id = "hearth";
          name = "Hearth";
          github_repo = "<owner>/hearth";
          repo_path = "<src-dir>/hearth";
          packages = [ ];
          url_patterns = [ "hearth" "8443" ];
          autonomy = "triage";
          verify_cmd = "go test -race ./...";
        }
        {
          id = "openhid";
          name = "OpenHID";
          github_repo = "<owner>/openhid";
          repo_path = "<src-dir>/openhid";
          packages = [ "com.openhid.openhid" ];
          url_patterns = [ "openhid" ];
          autonomy = "triage";
        }
        {
          id = "chronicle";
          name = "Chronicle";
          github_repo = "<owner>/chronicle";
          repo_path = "<src-dir>/chronicle";
          packages = [ ];
          url_patterns = [ "chronicle" ];
          autonomy = "triage";
          verify_cmd = "go test -race ./...";
        }
        {
          id = "agentsync";
          name = "AgentSync";
          github_repo = "<owner>/agentsync";
          repo_path = "<src-dir>/agentsync";
          packages = [ ];
          url_patterns = [ "agentsync" ];
          autonomy = "triage";
          verify_cmd = "go test -race ./...";
        }
        {
          id = "dms-plugins";
          name = "DMS Plugins";
          github_repo = "<owner>/dms-plugins";
          repo_path = "<src-dir>/dms-plugins";
          packages = [ ];
          url_patterns = [ "dms-plugins" ];
          autonomy = "triage";
        }
        {
          id = "tinkering";
          name = "Tinkering";
          github_repo = "<owner>/tinkering";
          repo_path = "<src-dir>/tinkering";
          packages = [ ];
          url_patterns = [ "tinkering" ];
          autonomy = "triage";
        }
        {
          id = "dotfiles";
          name = "Dotfiles";
          github_repo = "<owner>/dotfiles";
          repo_path = "<dotfiles-dir>";
          packages = [ ];
          url_patterns = [ "dotfiles" ];
          autonomy = "triage";
          verify_cmd = "nix flake check";
        }
      ];
    };
  };
}
```

## Android App Build

The Nix dev shell on Linux bundles Go, JDK 17, Gradle, `android-tools`, `ffmpeg-headless`, and the Android SDK (`34`–`36`).

```bash
nix develop
cd android
./gradlew testDebugUnitTest assembleDebug
adb install -r app/build/outputs/apk/debug/app-debug.apk
```

After installing, open **cue** and configure:
- **Server URL:** `https://<host>.<tailnet>/cue`
- **Bearer token:** matching `CUE_BEARER_TOKEN` in `environmentFile` (if enabled)

### Mode A — Digital Assistant (`VoiceInteractionService`)

1. Open **Settings → Apps → Default apps → Digital assistant app**.
2. Select **cue**.
3. Long-press the power button or swipe from a bottom corner to capture the current screen, visible text, and spoken feedback.

### Mode B — Direct Overlay (`QuickCaptureActivity` + `AccessibilityService`)

1. Open **Settings → Accessibility → cue** and enable the accessibility service.
2. Bind a hardware shortcut, Quick Settings tile, or automation trigger to `QuickCaptureActivity`.
3. Trigger it from any app to capture immediately without replacing your default digital assistant.

## Desktop Hotkey (`desktop/cue-capture.sh`)

`desktop/cue-capture.sh` toggles capture on first/second press:
- **1st press:** grabs a screenshot (`grim` on Wayland, `screencapture -x` on macOS), detects the focused window (`niri`, `hyprctl`, `swaymsg`, `mmsg`, or `osascript`), and starts audio recording (`ffmpeg` or `pw-record`).
- **2nd press:** stops recording cleanly, uploads multipart data to `$CUE_SERVER_URL/api/v1/ingest`, cleans up temp files, and notifies.
- **`--cancel`:** aborts an active recording without uploading.

Environment variables:
- `CUE_SERVER_URL` — base server URL (defaults to `https://legion.tailc4d4bc.ts.net/cue`).
- `CUE_BEARER_TOKEN` — optional bearer token.
- `CUE_PROJECT_HINT` — optional default project ID.

Example compositor keybindings:

```kdl
// niri
binds {
    Mod+Shift+C { spawn "/path/to/cue/desktop/cue-capture.sh"; }
    Mod+Ctrl+Shift+C { spawn "/path/to/cue/desktop/cue-capture.sh" "--cancel"; }
}
```

```ini
# Hyprland
bind = SUPER SHIFT, C, exec, /path/to/cue/desktop/cue-capture.sh
bind = SUPER CTRL SHIFT, C, exec, /path/to/cue/desktop/cue-capture.sh --cancel
```

```sway
# Sway
bindsym $mod+Shift+c exec /path/to/cue/desktop/cue-capture.sh
bindsym $mod+Ctrl+Shift+c exec /path/to/cue/desktop/cue-capture.sh --cancel
```

## Privacy & Isolation

- Raw screenshots and audio stay on the daemon host in `data_dir` and are never uploaded to public issue trackers.
- Automated coding agents always run in isolated git worktrees under `<data_dir>/worktrees/<project>/<capture-id>`, never inside live checkouts.
