#!/usr/bin/env bash
# team-guard : chaque rôle reste dans sa zone, et chaque PR reste sous la limite de taille.
#
# Copié dans chaque dépôt sous .github/team-guard.sh. Lancé par la CI (workflow team-guard)
# et utilisable en local, y compris dans Git Bash sous Windows :
#   bash .github/team-guard.sh --base origin/main
#
# Options :
#   --base <ref>        branche ou SHA de base (obligatoire)
#   --head <ref>        tête à vérifier (défaut : HEAD)
#   --branch <nom>      nom de la branche de tête (défaut : branche courante)
#   --config-ref <ref>  où lire .orca-team.yml (défaut : --base, pour qu'une PR ne puisse
#                       pas élargir ses propres limites)
#   --labels <liste>    labels de la PR, séparés par des virgules (CI)
#   --label-actor <log> compte qui a posé le label de dérogation en dernier (CI)
#   --print-override-label  affiche le nom du label de dérogation configuré, puis sort
#
# Les commits de l'équipe portent un trailer `Team-Role: tests|dev`.
#   tests → uniquement les dossiers lanes.acceptance
#   dev   → tout sauf lanes.acceptance et lanes.protected
# Sur une branche team/*, un commit sans rôle (ou avec un rôle inconnu) est traité comme dev :
# oublier le trailer ne permet pas de sortir de sa zone. Sur les autres branches, les commits
# sans rôle sont ceux de l'owner et ne sont pas vérifiés.
#
# Codes de sortie : 0 OK · 1 règle enfreinte · 2 erreur d'usage ou de configuration.
set -uo pipefail

BASE="" HEAD_REF="HEAD" BRANCH="" CONFIG_REF="" LABELS="" LABEL_ACTOR="" PRINT_LABEL=false
while [[ $# -gt 0 ]]; do
  case "$1" in
    --base) BASE="${2:-}"; shift 2 ;;
    --head) HEAD_REF="${2:-}"; shift 2 ;;
    --branch) BRANCH="${2:-}"; shift 2 ;;
    --config-ref) CONFIG_REF="${2:-}"; shift 2 ;;
    --labels) LABELS="${2:-}"; shift 2 ;;
    --label-actor) LABEL_ACTOR="${2:-}"; shift 2 ;;
    --print-override-label) PRINT_LABEL=true; shift ;;
    -h|--help) sed -n '2,26p' "$0"; exit 0 ;;
    *) echo "Option inconnue : $1" >&2; exit 2 ;;
  esac
done
if [[ "$PRINT_LABEL" == true && -z "$BASE" ]]; then BASE="HEAD"; fi
[[ -n "$BASE" ]] || { echo "Il manque --base (ex. --base origin/main)." >&2; exit 2; }
[[ -n "$CONFIG_REF" ]] || CONFIG_REF="$BASE"
[[ -n "$BRANCH" ]] || BRANCH="$(git rev-parse --abbrev-ref HEAD 2>/dev/null || true)"

git rev-parse -q --verify "$BASE^{commit}" >/dev/null || { echo "Base introuvable : $BASE" >&2; exit 2; }
git rev-parse -q --verify "$HEAD_REF^{commit}" >/dev/null || { echo "Tête introuvable : $HEAD_REF" >&2; exit 2; }

# --- Configuration -----------------------------------------------------------------------
# .orca-team.yml lu depuis la base. Sous-ensemble YAML volontairement simple : sections de
# premier niveau, clés indentées de 2 espaces, valeurs scalaires, listes en `- x` ou `[x, y]`.
CONFIG="$(git show "$CONFIG_REF:.orca-team.yml" 2>/dev/null || true)"
if [[ -z "$CONFIG" ]]; then
  echo "::warning::.orca-team.yml absent de $CONFIG_REF : valeurs par défaut." >&2
fi

cfg() { # cfg <section> <clé> : affiche la valeur, ou les éléments de la liste, un par ligne
  printf '%s\n' "$CONFIG" | awk -v s="$1" -v k="$2" '
    function trim(x) { sub(/^[ \t]+/, "", x); sub(/[ \t\r]+$/, "", x); return x }
    function unq(x) { x = trim(x); if (x ~ /^".*"$/ || x ~ /^\047.*\047$/) x = substr(x, 2, length(x) - 2); return x }
    function emit(v,   n, i, parts) {
      v = trim(v)
      if (v ~ /^\[.*\]$/) {
        v = substr(v, 2, length(v) - 2); n = split(v, parts, ",")
        for (i = 1; i <= n; i++) if (unq(parts[i]) != "") print unq(parts[i])
      } else if (v != "") print unq(v)
    }
    { line = $0; sub(/\r$/, "", line) }
    line ~ /^[ \t]*(#|$)/ { next }
    { sub(/[ \t]+#.*$/, "", line) }
    line ~ /^[^ \t]/ { insec = (line ~ ("^" s ":")); inkey = 0; next }
    insec && line ~ /^  [^ \t-]/ {
      t = trim(line); i = index(t, ":")
      if (i > 0 && substr(t, 1, i - 1) == k) { inkey = 1; emit(substr(t, i + 1)) } else inkey = 0
      next
    }
    insec && inkey && line ~ /^[ \t]+- / { v = line; sub(/^[ \t]+- /, "", v); emit(v) }
  '
}

mapfile -t ACCEPTANCE < <(cfg lanes acceptance)
mapfile -t PROTECTED < <(cfg lanes protected)
mapfile -t IGNORE < <(cfg limits ignore)
mapfile -t INCLUDE < <(cfg limits include)
COUNT="$(cfg limits count | head -n1)"
mapfile -t OVERRIDE_BY < <(cfg limits override_by)
MAX_LINES="$(cfg limits max_lines | head -n1)"
MAX_FILES="$(cfg limits max_files | head -n1)"
OVERRIDE_LABEL="$(cfg limits override_label | head -n1)"
APPLY_TO="$(cfg limits apply_to | head -n1)"

[[ ${#ACCEPTANCE[@]} -gt 0 ]] || ACCEPTANCE=("acceptance/")
[[ ${#PROTECTED[@]} -gt 0 ]] || PROTECTED=(".github/" ".orca-team.yml")
[[ ${#IGNORE[@]} -gt 0 ]] || IGNORE=(".claude/*" "*go.sum" "*Cargo.lock" "*package-lock.json" "*pnpm-lock.yaml" "*yarn.lock")
: "${MAX_LINES:=400}" "${MAX_FILES:=0}" "${COUNT:=added}" "${OVERRIDE_LABEL:=size:approved}" "${APPLY_TO:=all}"
[[ "$COUNT" == added || "$COUNT" == changed ]] || { echo "limits.count doit valoir added ou changed." >&2; exit 2; }
if [[ "$PRINT_LABEL" == true ]]; then echo "$OVERRIDE_LABEL"; exit 0; fi
[[ "$MAX_LINES" =~ ^[0-9]+$ && "$MAX_FILES" =~ ^[0-9]+$ ]] || { echo "limits.max_lines et limits.max_files doivent être des nombres." >&2; exit 2; }

# Un chemin est dans une zone s'il commence par un préfixe de la liste (dossier) ou lui est égal (fichier).
in_list() { # in_list <chemin> <préfixes...>
  local f="$1" p; shift
  for p in "$@"; do [[ "$f" == "$p" || "$f" == "$p"* ]] && return 0; done
  return 1
}
ignored() { # exclu par limits.ignore, ou absent de limits.include (si include est renseigné)
  local f="$1" p   # motifs glob : * correspond à n'importe quoi, / compris
  for p in "${IGNORE[@]}"; do [[ "$f" == $p ]] && return 0; done
  [[ ${#INCLUDE[@]} -eq 0 ]] && return 1
  for p in "${INCLUDE[@]}"; do [[ "$f" == $p ]] && return 1; done
  return 0
}

team_branch=false; [[ "$BRANCH" == team/* ]] && team_branch=true
status=0
echo "Zones : acceptance=[${ACCEPTANCE[*]}] protected=[${PROTECTED[*]}] · branche=$BRANCH (équipe : $team_branch)"

# --- 1. Chaque commit reste dans sa zone ---------------------------------------------------
while read -r sha; do
  [[ -n "$sha" ]] || continue
  role="$(git log -1 --format='%(trailers:key=Team-Role,valueonly)' "$sha" | head -n1 | tr -d '[:space:]' | tr '[:upper:]' '[:lower:]')"
  subject="$(git log -1 --format='%s' "$sha")"
  case "$role" in
    tests|dev) lane="$role" ;;
    *)
      if [[ "$team_branch" != true ]]; then continue; fi
      [[ -n "$role" ]] && echo "::warning::Rôle inconnu « $role » sur ${sha:0:7}, traité comme dev."
      lane="dev"; role="${role:-sans rôle}" ;;
  esac
  bad=()
  while IFS= read -r f; do
    [[ -n "$f" ]] || continue
    case "$lane" in
      tests) in_list "$f" "${ACCEPTANCE[@]}" || bad+=("$f") ;;
      dev) if in_list "$f" "${ACCEPTANCE[@]}" || in_list "$f" "${PROTECTED[@]}"; then bad+=("$f"); fi ;;
    esac
  done < <(git -c core.quotepath=off diff-tree --no-commit-id --name-only -r "$sha")
  if [[ ${#bad[@]} -gt 0 ]]; then
    echo "::error::Commit ${sha:0:7} ($role) « $subject » sort de sa zone :"
    printf '  - %s\n' "${bad[@]}"
    status=1
  else
    echo "OK ${sha:0:7} ($role) « $subject »"
  fi
done < <(git rev-list --reverse --no-merges "$BASE..$HEAD_REF")

# --- 2. Taille de la PR ------------------------------------------------------------------
if [[ "$APPLY_TO" == "team" && "$team_branch" != true ]]; then
  echo "Taille : non vérifiée (limits.apply_to = team, branche hors équipe)."
else
  lines=0 files=0 skipped=0
  while IFS=$'\t' read -r added deleted path; do
    [[ -n "${path:-}" ]] || continue
    # Renommage : "ancien => nouveau" ou "dir/{a => b}/f" ; on garde le nouveau chemin.
    if [[ "$path" == *" => "* ]]; then
      if [[ "$path" == *"{"*"}"* ]]; then
        pre="${path%%\{*}"; rest="${path#*\{}"; mid="${rest%%\}*}"; post="${rest#*\}}"
        path="${pre}${mid#* => }${post}"; path="${path//\/\//\/}"
      else
        path="${path#* => }"
      fi
    fi
    if ignored "$path"; then skipped=$((skipped + 1)); continue; fi
    files=$((files + 1))
    [[ "$added" =~ ^[0-9]+$ ]] && lines=$((lines + added))
    [[ "$COUNT" == changed && "$deleted" =~ ^[0-9]+$ ]] && lines=$((lines + deleted))
  done < <(git -c core.quotepath=off diff --numstat "$BASE...$HEAD_REF")

  what="ajoutées"; [[ "$COUNT" == changed ]] && what="modifiées"
  file_limit="$MAX_FILES"; [[ "$MAX_FILES" == 0 ]] && file_limit="aucune"
  echo "Taille : $lines lignes $what, $files fichiers comptés ($skipped ignorés) · limite : $MAX_LINES lignes, fichiers : $file_limit"
  if (( lines > MAX_LINES || (MAX_FILES > 0 && files > MAX_FILES) )); then
    has_label=false
    IFS=',' read -r -a label_list <<< "$LABELS"
    for l in "${label_list[@]}"; do [[ "$(echo "$l" | xargs)" == "$OVERRIDE_LABEL" ]] && has_label=true; done
    allowed=false
    if [[ "$has_label" == true && -n "$LABEL_ACTOR" ]]; then
      for a in "${OVERRIDE_BY[@]}"; do [[ "${a,,}" == "${LABEL_ACTOR,,}" ]] && allowed=true; done
    fi
    if [[ "$allowed" == true ]]; then
      echo "::warning::PR trop grosse, mais dérogation « $OVERRIDE_LABEL » posée par $LABEL_ACTOR."
    else
      echo "::error::PR trop grosse : $lines lignes $what / $MAX_LINES, $files fichiers / $file_limit. Découpe-la."
      if [[ "$has_label" == true ]]; then
        echo "  Le label « $OVERRIDE_LABEL » a été posé par « ${LABEL_ACTOR:-inconnu} », qui n'est pas dans limits.override_by."
      elif [[ ${#OVERRIDE_BY[@]} -gt 0 ]]; then
        echo "  Dérogation possible : label « $OVERRIDE_LABEL » posé par ${OVERRIDE_BY[*]}."
      fi
      status=1
    fi
  fi
fi

exit $status
