# cue HTTP API Contract (v1)

All clients (Android overlay app, desktop hotkey script, CLI) communicate with the `cue` server using this contract.

When served behind a reverse proxy with prefix stripping (e.g. `https://<host>/cue/`), paths below are relative to the mount prefix.

## Authentication

When the server has a non-empty bearer token configured (via `auth.bearer_token_env`), every endpoint except `GET /health` requires:

```http
Authorization: Bearer <token>
```

Missing or invalid tokens return `401 Unauthorized` with `{"error":"unauthorized"}`.

## Endpoints

### `GET /health`

Health check (unauthenticated).

**Response `200 OK`:**
```json
{
  "status": "ok",
  "version": "dev"
}
```

### `POST /api/v1/ingest`

Upload a new voice + optional screenshot capture (`multipart/form-data`, max 25 MB).

**Form fields:**
- `audio` *(required file)*: `.ogg` (Opus), `.m4a`, `.wav`, or `.webm`.
- `screenshot` *(optional file)*: `.webp` or `.png`.
- `metadata` *(optional JSON string)*:

```json
{
  "device": "android-phone",
  "trigger_mode": "assist",
  "package_name": "com.example.app",
  "activity_name": "MainActivity",
  "url": "https://example.local/app",
  "window_title": "Example App",
  "visible_text": ["Rest Timer", "Skip Rest", "+15s"],
  "project_hint": "",
  "captured_at": "2026-12-21T17:00:00Z"
}
```

`trigger_mode` values: `"assist"` | `"fn_overlay"` | `"desktop"` | `"cli"`.

**Response `202 Accepted`:**
```json
{
  "id": "20261221-170000-abcd1234",
  "status": "queued",
  "created_at": "2026-12-21T17:00:00Z"
}
```

### `GET /api/v1/captures`

List recent captures newest-first. Optional query param `?limit=30` (default `30`, max `200`).

**Response `200 OK`:**
```json
{
  "captures": [
    {
      "id": "20261221-170000-abcd1234",
      "status": "pr_opened",
      "created_at": "2026-12-21T17:00:00Z",
      "updated_at": "2026-12-21T17:04:12Z",
      "project_id": "vitalis",
      "title": "Move Skip Rest button below timer",
      "transcript": "Move this skip button below the 3D view",
      "issue_url": "https://github.com/owner/repo/issues/42",
      "pr_url": "https://github.com/owner/repo/pull/43",
      "clarification_question": "",
      "error": ""
    }
  ]
}
```

### `GET /api/v1/captures/{id}`

Fetch full details of a single capture.

**Response `200 OK`:**
```json
{
  "id": "20261221-170000-abcd1234",
  "status": "pr_opened",
  "created_at": "2026-12-21T17:00:00Z",
  "updated_at": "2026-12-21T17:04:12Z",
  "metadata": {
    "device": "android-phone",
    "trigger_mode": "assist",
    "package_name": "com.example.app",
    "activity_name": "MainActivity",
    "url": "",
    "window_title": "Example App",
    "visible_text": ["Skip Rest"],
    "project_hint": "",
    "captured_at": "2026-12-21T17:00:00Z"
  },
  "transcript": "Move this skip button below the 3D view",
  "follow_ups": [],
  "ticket": {
    "project_id": "vitalis",
    "confidence": 0.96,
    "title": "Move Skip Rest button below timer",
    "summary": "Reposition the Skip Rest button underneath the 3D exercise view.",
    "problem": "Button placement is inconvenient during workouts.",
    "expected_behavior": "Skip Rest button appears below the 3D mannequin canvas.",
    "screen_context": "Workout Player screen",
    "scope": "ui",
    "needs_clarification": false,
    "clarification_question": ""
  },
  "issue_url": "https://github.com/owner/repo/issues/42",
  "pr_url": "https://github.com/owner/repo/pull/43",
  "branch": "cue/20261221-170000-abcd1234-move-skip-rest-button",
  "clarification_question": "",
  "error": "",
  "has_screenshot": true,
  "has_audio": true
}
```

### `POST /api/v1/captures/{id}/reply`

Append a follow-up answer (for clarification or future conversational cross-talk) and re-enqueue the capture.

Accepts either:
- `application/json`: `{"text": "Yes, move it to the bottom action bar."}`
- `multipart/form-data`: `audio` file (transcribed and appended to `follow_ups`).

**Response `202 Accepted`:**
```json
{
  "id": "20261221-170000-abcd1234",
  "status": "queued",
  "updated_at": "2026-12-21T17:05:00Z"
}
```

### `POST /api/v1/captures/{id}/retry`

Re-enqueue a failed or stalled capture.

**Response `202 Accepted`:**
```json
{
  "id": "20261221-170000-abcd1234",
  "status": "queued",
  "updated_at": "2026-12-21T17:05:00Z"
}
```

### `GET /api/v1/assets/{id}/{filename}`

Serve a locally stored capture asset (e.g. `screen.webp`, `audio.ogg`). Path traversal is strictly rejected. Intended for private/tailnet-only access.

### `GET /api/v1/projects`

Return configured project routing entries (without local filesystem paths).

**Response `200 OK`:**
```json
{
  "projects": [
    {
      "id": "vitalis",
      "name": "Vitalis",
      "github_repo": "mirza-src/vitalis",
      "packages": ["dev.vitalis.app"],
      "url_patterns": ["vitalis"]
    }
  ]
}
```

## Capture Status Lifecycle

`queued` -> `transcribing` -> `triaging` -> (`needs_clarification` | `ticket_created` -> `working` -> `pr_opened` | `done` | `failed`)

## Error Format

All `4xx`/`5xx` JSON responses use:

```json
{
  "error": "human-readable description"
}
```
