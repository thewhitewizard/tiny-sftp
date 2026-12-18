#!/usr/bin/env bash
# Hook Claude Code PreToolUse (Bash), facultatif : bloque `git push` et `gh pr create`
# quand team-guard échoue. Le hook git pre-push couvre déjà Claude ET Codex ; celui-ci
# ajoute seulement le blocage de `gh pr create` côté Claude. Exit 2 = bloqué, stderr montré à Claude.
input=$(cat)
grep -Eq '(git[[:space:]]+push|gh[[:space:]]+pr[[:space:]]+create)' <<<"$input" || exit 0
cd "${CLAUDE_PROJECT_DIR:-.}" || exit 0
[[ -f .github/team-guard.sh ]] || exit 0
base="$(git symbolic-ref -q --short refs/remotes/origin/HEAD 2>/dev/null || echo origin/main)"
GIT_TERMINAL_PROMPT=0 timeout 15 git fetch -q origin "${base#origin/}" 2>/dev/null || true
if ! out=$(bash .github/team-guard.sh --base "$base" 2>&1); then
  echo "$out" >&2
  exit 2
fi
exit 0
