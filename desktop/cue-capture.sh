#!/usr/bin/env bash
set -euo pipefail

# Toggle-style desktop capture client for cue.
# 1st invocation: captures a screenshot immediately and starts mic recording.
# 2nd invocation: stops recording cleanly, uploads to /api/v1/ingest, cleans up.
# --cancel:       aborts an in-progress recording without uploading.

CUE_SERVER_URL="${CUE_SERVER_URL:-https://legion.tailc4d4bc.ts.net/cue}"
CUE_BEARER_TOKEN="${CUE_BEARER_TOKEN:-}"
CUE_PROJECT_HINT="${CUE_PROJECT_HINT:-}"
CUE_DEVICE="${CUE_DEVICE:-$(hostname -s 2>/dev/null || hostname)}"

RUNTIME_DIR="${XDG_RUNTIME_DIR:-/tmp}"
PID_FILE="${RUNTIME_DIR}/cue-capture.pid"
STATE_FILE="${RUNTIME_DIR}/cue-capture.state"

notify() {
  local title="$1"
  local body="${2:-}"
  if command -v notify-send >/dev/null 2>&1; then
    notify-send -a cue "$title" "$body" >/dev/null 2>&1 || true
  elif [[ "$(uname -s)" == "Darwin" ]] && command -v osascript >/dev/null 2>&1; then
    osascript -e "display notification \"${body//\"/\\\"}\" with title \"${title//\"/\\\"}\"" >/dev/null 2>&1 || true
  else
    printf '[%s] %s\n' "$title" "$body" >&2
  fi
}

json_escape() {
  local s="$1"
  s="${s//\\/\\\\}"
  s="${s//\"/\\\"}"
  s="${s//$'\n'/\\n}"
  s="${s//$'\r'/\\r}"
  s="${s//$'\t'/\\t}"
  printf '%s' "$s"
}

is_running() {
  local pid="$1"
  [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null
}

read_state_var() {
  local key="$1"
  [[ -f "$STATE_FILE" ]] || return 1
  local line
  while IFS= read -r line; do
    if [[ "$line" == "${key}="* ]]; then
      printf '%s' "${line#"${key}="}"
      return 0
    fi
  done <"$STATE_FILE"
  return 1
}

stop_recorder() {
  local pid="$1"
  if ! is_running "$pid"; then
    return 0
  fi

  # Send SIGINT first so ffmpeg / pw-record flushes container headers cleanly.
  kill -INT "$pid" 2>/dev/null || true
  local i
  for ((i = 0; i < 50; i++)); do
    if ! is_running "$pid"; then
      return 0
    fi
    sleep 0.1
  done

  kill -TERM "$pid" 2>/dev/null || true
  for ((i = 0; i < 20; i++)); do
    if ! is_running "$pid"; then
      return 0
    fi
    sleep 0.1
  done

  kill -KILL "$pid" 2>/dev/null || true
}

cleanup_files() {
  local tmp_dir="${1:-}"
  rm -f "$PID_FILE" "$STATE_FILE"
  if [[ -n "$tmp_dir" && -d "$tmp_dir" ]]; then
    rm -rf "$tmp_dir"
  fi
}

detect_window_info() {
  local app=""
  local title=""
  local os
  os="$(uname -s)"

  if [[ "$os" == "Darwin" ]]; then
    if command -v osascript >/dev/null 2>&1; then
      app="$(osascript -e 'tell application "System Events" to get name of first application process whose frontmost is true' 2>/dev/null || true)"
      title="$(osascript -e 'tell application "System Events" to tell (first application process whose frontmost is true) to get name of front window' 2>/dev/null || true)"
    fi
  else
    if command -v niri >/dev/null 2>&1 && command -v jq >/dev/null 2>&1; then
      local out
      out="$(niri msg -j focused-window 2>/dev/null || true)"
      if [[ -n "$out" ]]; then
        app="$(printf '%s' "$out" | jq -r '.app_id // empty' 2>/dev/null || true)"
        title="$(printf '%s' "$out" | jq -r '.title // empty' 2>/dev/null || true)"
      fi
    fi

    if [[ -z "$app" && -z "$title" ]] && command -v hyprctl >/dev/null 2>&1 && command -v jq >/dev/null 2>&1; then
      local out
      out="$(hyprctl activewindow -j 2>/dev/null || true)"
      if [[ -n "$out" ]]; then
        app="$(printf '%s' "$out" | jq -r '.class // empty' 2>/dev/null || true)"
        title="$(printf '%s' "$out" | jq -r '.title // empty' 2>/dev/null || true)"
      fi
    fi

    if [[ -z "$app" && -z "$title" ]] && command -v swaymsg >/dev/null 2>&1 && command -v jq >/dev/null 2>&1; then
      local out
      out="$(swaymsg -t get_tree 2>/dev/null || true)"
      if [[ -n "$out" ]]; then
        app="$(printf '%s' "$out" | jq -r '.. | select(.focused? == true) | (.app_id // .window_properties.class // empty)' 2>/dev/null | head -n1 || true)"
        title="$(printf '%s' "$out" | jq -r '.. | select(.focused? == true) | (.name // empty)' 2>/dev/null | head -n1 || true)"
      fi
    fi

    if [[ -z "$app" && -z "$title" ]] && command -v mmsg >/dev/null 2>&1; then
      local out
      out="$(mmsg -g -c 2>/dev/null || true)"
      if [[ -n "$out" ]]; then
        title="$(printf '%s\n' "$out" | sed -n 's/.*title[=:][[:space:]]*//p' | head -n1 || true)"
        app="$(printf '%s\n' "$out" | sed -n 's/.*appid[=:][[:space:]]*//p' | head -n1 || true)"
      fi
    fi
  fi

  ACTIVE_APP="$app"
  ACTIVE_TITLE="$title"
}

take_screenshot() {
  local out_file="$1"
  local os
  os="$(uname -s)"

  if [[ "$os" == "Darwin" ]]; then
    if command -v screencapture >/dev/null 2>&1; then
      screencapture -x "$out_file" 2>/dev/null || return 1
      return 0
    fi
  else
    if command -v grim >/dev/null 2>&1; then
      grim "$out_file" 2>/dev/null || return 1
      return 0
    fi
  fi
  return 1
}

write_metadata() {
  local out_file="$1"
  local captured_at="$2"
  local app="$3"
  local title="$4"

  if command -v jq >/dev/null 2>&1; then
    jq -n \
      --arg device "$CUE_DEVICE" \
      --arg trigger_mode "desktop" \
      --arg package_name "$app" \
      --arg window_title "$title" \
      --arg project_hint "$CUE_PROJECT_HINT" \
      --arg captured_at "$captured_at" \
      '{
        device: $device,
        trigger_mode: $trigger_mode,
        package_name: $package_name,
        activity_name: "",
        url: "",
        window_title: $window_title,
        visible_text: [],
        project_hint: $project_hint,
        captured_at: $captured_at
      }' >"$out_file"
  else
    cat >"$out_file" <<EOF
{
  "device": "$(json_escape "$CUE_DEVICE")",
  "trigger_mode": "desktop",
  "package_name": "$(json_escape "$app")",
  "activity_name": "",
  "url": "",
  "window_title": "$(json_escape "$title")",
  "visible_text": [],
  "project_hint": "$(json_escape "$CUE_PROJECT_HINT")",
  "captured_at": "$(json_escape "$captured_at")"
}
EOF
  fi
}

launch_recorder() {
  # Enable job control briefly so the backgrounded recorder inherits default
  # SIGINT handling (POSIX ignores SIGINT for async commands otherwise).
  set -m
  "$@" </dev/null >/dev/null 2>&1 &
  REC_PID=$!
  set +m
}

start_recording() {
  local tmp_dir shot_file meta_file audio_file captured_at rec_pid os
  tmp_dir="$(mktemp -d "${TMPDIR:-/tmp}/cue-capture.XXXXXX")"
  shot_file="${tmp_dir}/screen.png"
  meta_file="${tmp_dir}/metadata.json"
  captured_at="$(date -u +"%Y-%m-%dT%H:%M:%SZ")"
  os="$(uname -s)"
  REC_PID=""

  ACTIVE_APP=""
  ACTIVE_TITLE=""
  detect_window_info

  if ! take_screenshot "$shot_file"; then
    shot_file=""
    notify "cue" "Screenshot unavailable; recording audio only"
  fi

  write_metadata "$meta_file" "$captured_at" "$ACTIVE_APP" "$ACTIVE_TITLE"

  if [[ "$os" == "Darwin" ]]; then
    if ! command -v ffmpeg >/dev/null 2>&1; then
      cleanup_files "$tmp_dir"
      notify "cue capture failed" "ffmpeg not found"
      exit 1
    fi
    audio_file="${tmp_dir}/audio.wav"
    launch_recorder ffmpeg -nostdin -loglevel error -y -f avfoundation -i ":default" -ac 1 -ar 16000 "$audio_file"
    rec_pid="$REC_PID"
  else
    if command -v ffmpeg >/dev/null 2>&1 && command -v pactl >/dev/null 2>&1 && pactl info >/dev/null 2>&1; then
      audio_file="${tmp_dir}/audio.ogg"
      launch_recorder ffmpeg -nostdin -loglevel error -y -f pulse -i default -ac 1 -c:a libopus -b:a 32k "$audio_file"
      rec_pid="$REC_PID"
    elif command -v pw-record >/dev/null 2>&1; then
      audio_file="${tmp_dir}/audio.wav"
      launch_recorder pw-record --rate 16000 --channels 1 "$audio_file"
      rec_pid="$REC_PID"
    elif command -v ffmpeg >/dev/null 2>&1; then
      audio_file="${tmp_dir}/audio.wav"
      launch_recorder ffmpeg -nostdin -loglevel error -y -f alsa -i default -ac 1 -ar 16000 "$audio_file"
      rec_pid="$REC_PID"
    else
      cleanup_files "$tmp_dir"
      notify "cue capture failed" "Neither ffmpeg nor pw-record found"
      exit 1
    fi
  fi

  sleep 0.2
  if ! is_running "$rec_pid"; then
    cleanup_files "$tmp_dir"
    notify "cue capture failed" "Audio recorder exited immediately"
    exit 1
  fi

  printf '%s\n' "$rec_pid" >"$PID_FILE"
  {
    printf 'TMP_DIR=%s\n' "$tmp_dir"
    printf 'AUDIO_FILE=%s\n' "$audio_file"
    printf 'SHOT_FILE=%s\n' "$shot_file"
    printf 'META_FILE=%s\n' "$meta_file"
  } >"$STATE_FILE"

  notify "cue: recording..." "Press hotkey again to send, or --cancel to abort"
}

finish_and_upload() {
  local rec_pid tmp_dir audio_file shot_file meta_file
  rec_pid="$(cat "$PID_FILE" 2>/dev/null || true)"
  tmp_dir="$(read_state_var TMP_DIR || true)"
  audio_file="$(read_state_var AUDIO_FILE || true)"
  shot_file="$(read_state_var SHOT_FILE || true)"
  meta_file="$(read_state_var META_FILE || true)"

  stop_recorder "$rec_pid"

  if [[ -z "$audio_file" || ! -s "$audio_file" ]]; then
    cleanup_files "$tmp_dir"
    notify "cue capture failed" "Recorded audio file is missing or empty"
    exit 1
  fi

  local -a curl_args=(
    -fsS
    --max-time 60
    -X POST
  )

  if [[ -n "$CUE_BEARER_TOKEN" ]]; then
    curl_args+=(-H "Authorization: Bearer ${CUE_BEARER_TOKEN}")
  fi

  curl_args+=(-F "audio=@${audio_file}")

  if [[ -n "$shot_file" && -s "$shot_file" ]]; then
    curl_args+=(-F "screenshot=@${shot_file}")
  fi

  if [[ -n "$meta_file" && -s "$meta_file" ]]; then
    curl_args+=(-F "metadata=<${meta_file}")
  fi

  local url="${CUE_SERVER_URL%/}/api/v1/ingest"
  local response=""
  if response="$(curl "${curl_args[@]}" "$url" 2>&1)"; then
    local capture_id=""
    if command -v jq >/dev/null 2>&1; then
      capture_id="$(printf '%s' "$response" | jq -r '.id // empty' 2>/dev/null || true)"
    else
      capture_id="$(printf '%s' "$response" | sed -n 's/.*"id"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1 || true)"
    fi
    cleanup_files "$tmp_dir"
    notify "cue: queued" "${capture_id:-Uploaded successfully}"
  else
    cleanup_files "$tmp_dir"
    notify "cue upload failed" "$response"
    exit 1
  fi
}

cancel_recording() {
  if [[ ! -f "$PID_FILE" ]]; then
    cleanup_files "$(read_state_var TMP_DIR || true)"
    notify "cue" "No active recording"
    exit 0
  fi

  local rec_pid tmp_dir
  rec_pid="$(cat "$PID_FILE" 2>/dev/null || true)"
  tmp_dir="$(read_state_var TMP_DIR || true)"
  stop_recorder "$rec_pid"
  cleanup_files "$tmp_dir"
  notify "cue" "Capture cancelled"
}

main() {
  if [[ "${1:-}" == "--cancel" ]]; then
    cancel_recording
    exit 0
  fi

  if [[ -f "$PID_FILE" ]]; then
    local existing_pid
    existing_pid="$(cat "$PID_FILE" 2>/dev/null || true)"
    if is_running "$existing_pid"; then
      finish_and_upload
      exit 0
    fi
    # Stale PID file from an interrupted run.
    cleanup_files "$(read_state_var TMP_DIR || true)"
  fi

  start_recording
}

main "$@"
