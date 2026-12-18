#!/usr/bin/env bash
# Hook Claude Code PostToolUse (Edit|Write|MultiEdit) : formate le fichier que Claude vient
# de modifier (Go, Rust, Vue/TS). Extension de ton hook gofmt. Codex est couvert par le
# hook git pre-commit, qui appelle le même script.
input=$(cat)
file=$(grep -o '"file_path"[[:space:]]*:[[:space:]]*"[^"]*"' <<<"$input" | head -n1 | sed -E 's/.*"([^"]*)"$/\1/')
file="${file//\\\\/\/}"   # chemins Windows échappés en JSON : C:\\x\\y → C:/x/y
[[ -n "$file" && -f "$file" ]] || exit 0
root="${CLAUDE_PROJECT_DIR:-$(git -C "$(dirname "$file")" rev-parse --show-toplevel 2>/dev/null)}"
fmt="$root/.github/format-file.sh"
[[ -f "$fmt" ]] || exit 0
bash "$fmt" "$file" || true   # ne bloque jamais Claude : le pre-commit et la CI s'en chargent
exit 0
