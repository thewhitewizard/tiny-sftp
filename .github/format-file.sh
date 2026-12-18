#!/usr/bin/env bash
# Formate un ou plusieurs fichiers selon leur langage. Sans outil disponible : ne fait rien.
#   Go          gofmt -s -w
#   Rust        rustfmt, édition lue dans le Cargo.toml le plus proche
#   Vue/TS/JS   Prettier, seulement s'il est installé dans le projet (jamais téléchargé)
# Usage : bash .github/format-file.sh <fichier>...
# Appelé par le hook git pre-commit (Claude, Codex, toi) et par le hook Claude PostToolUse.
set -uo pipefail

rust_edition() { # édition du Cargo.toml le plus proche, 2021 par défaut
  local dir; dir="$(cd "$(dirname "$1")" && pwd)"
  while [[ -n "$dir" && "$dir" != "/" ]]; do
    if [[ -f "$dir/Cargo.toml" ]]; then
      local e; e="$(grep -Eo '^[[:space:]]*edition[[:space:]]*=[[:space:]]*"[0-9]+"' "$dir/Cargo.toml" | head -n1 | grep -Eo '[0-9]+')"
      echo "${e:-2021}"; return
    fi
    dir="$(dirname "$dir")"
  done
  echo 2021
}

prettier_bin() { # prettier local au projet du fichier, sinon rien
  local dir; dir="$(cd "$(dirname "$1")" && pwd)"
  while [[ -n "$dir" && "$dir" != "/" ]]; do
    for b in "$dir/node_modules/.bin/prettier" "$dir/node_modules/.bin/prettier.cmd"; do
      [[ -x "$b" || -f "$b" ]] && { echo "$b"; return; }
    done
    dir="$(dirname "$dir")"
  done
}

status=0
for f in "$@"; do
  [[ -f "$f" ]] || continue
  case "$f" in
    *.go)
      command -v gofmt >/dev/null && { gofmt -s -w "$f" || status=1; } ;;
    *.rs)
      command -v rustfmt >/dev/null && { rustfmt --edition "$(rust_edition "$f")" "$f" || status=1; } ;;
    *.vue|*.ts|*.tsx|*.js|*.jsx|*.mjs|*.cjs|*.css|*.scss)
      p="$(prettier_bin "$f")"
      [[ -n "$p" ]] && { "$p" --write --log-level warn "$f" || status=1; } ;;
  esac
done
exit $status
