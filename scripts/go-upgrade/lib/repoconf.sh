#!/bin/bash
# Copyright 2026 The kpt Authors
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#      http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# Per-repository configuration: <repo>/.go-upgrade.conf
# Sourced by upgrade.sh — do not execute directly.
#
# Each repository describes its own files, so a change in that repo (a new
# Dockerfile, a moved Makefile) updates its config in the same PR.
# The file is parsed as data and never sourced or executed.
#
# Format: one "KEYWORD VALUE" per line. Blank lines and lines starting with
# '#' are ignored; there are no end-of-line comments.
#   lint-makefile   PATH                          (at most once)
#   pin-go          MODULE_DIR_GLOB               ("." = repo root module)
#   exclude-module  MODULE_DIR_GLOB
#   exclude-dep     MODULE_PATH
#   ref             FILE|KIND|COUNT|PATTERN|IMAGE
#   audit-ignore    PATH_GLOB|HIT_GLOB|REASON
# All paths and globs are relative to the repository root.

# The CONF_* arrays are read in other lib files and through namerefs,
# which shellcheck cannot follow.
# shellcheck disable=SC2034
true

REPO_CONF_FILE=".go-upgrade.conf"

declare -A CONF_STATE=()          # repo -> ok | invalid
declare -A CONF_LINT_MAKEFILE=()
declare -A CONF_PIN_GO=()         # newline-separated lists
declare -A CONF_EXCLUDE_MODULE=()
declare -A CONF_EXCLUDE_DEP=()
declare -A CONF_REFS=()
declare -A CONF_AUDIT_IGNORE=()

# True if $1 is a non-empty relative path that cannot leave the repo.
conf_path_ok() {
  local p="$1"
  [[ -n "$p" && "$p" != /* && "/${p}/" != */../* ]]
}

# Append $3 to the newline-separated list in associative array $1[$2].
conf_append() {
  local -n _arr="$1"
  local key="$2" val="$3"
  if [[ -n "${_arr[$key]:-}" ]]; then
    _arr[$key]+=$'\n'"$val"
  else
    _arr[$key]="$val"
  fi
}

repo_conf_file() {
  local name="$1"
  if [[ -n "${GO_UPGRADE_CONF_DIR:-}" ]]; then
    echo "${GO_UPGRADE_CONF_DIR}/${name}.conf"
  else
    echo "$(ws)/${name}/${REPO_CONF_FILE}"
  fi
}

# Parse one repo's config into the CONF_* arrays.
# Returns non-zero (after record_failure) if the file is invalid.
load_repo_conf() {
  local name="$1"
  local file
  file="$(repo_conf_file "$name")"
  CONF_LINT_MAKEFILE[$name]=""
  CONF_PIN_GO[$name]=""
  CONF_EXCLUDE_MODULE[$name]=""
  CONF_EXCLUDE_DEP[$name]=""
  CONF_REFS[$name]=""
  CONF_AUDIT_IGNORE[$name]=""

  # A missing file is an error: without it, the repo's module exclusions and
  # lint Makefile would be silently ignored.
  if [[ ! -e "$file" && ! -L "$file" ]]; then
    if [[ -n "${GO_UPGRADE_CONF_DIR:-}" ]]; then
      err "${name}: GO_UPGRADE_CONF_DIR is set but ${file} does not exist"
    else
      err "${name}: no ${REPO_CONF_FILE} in the repo. Add one (see README.md), or set GO_UPGRADE_CONF_DIR to a directory with ${name}.conf"
    fi
    CONF_STATE[$name]=invalid
    record_failure "config: ${name} (missing ${file})"
    return 1
  fi
  if [[ -n "${GO_UPGRADE_CONF_DIR:-}" ]]; then
    warn "${name}: using config override ${file} instead of ${REPO_CONF_FILE} from the repo"
  fi

  local ok=true line lineno=0 kw val
  local where
  if [[ -L "$file" || ! -f "$file" ]]; then
    err "${name}: ${file} must be a regular file"
    ok=false
  else
    while IFS= read -r line || [[ -n "$line" ]]; do
      lineno=$((lineno + 1))
      where="${file}:${lineno}"
      if [[ "$line" == *$'\r'* ]]; then
        err "${where}: CRLF line endings are not supported"
        ok=false; continue
      fi
      [[ "$line" =~ ^[[:space:]]*(#.*)?$ ]] && continue
      if [[ ! "$line" =~ ^([a-z-]+)[[:space:]]+(.*[^[:space:]])[[:space:]]*$ ]]; then
        err "${where}: expected 'KEYWORD VALUE': ${line}"
        ok=false; continue
      fi
      kw="${BASH_REMATCH[1]}"
      val="${BASH_REMATCH[2]}"
      # Path and module values never contain whitespace. Rejecting it catches
      # end-of-line comments ("pin-go api  # lib"), which would otherwise
      # silently never match.
      case "$kw" in
        lint-makefile|pin-go|exclude-module|exclude-dep)
          if [[ "$val" =~ [[:space:]] ]]; then
            err "${where}: ${kw} value must not contain spaces (put comments on their own line): ${val}"
            ok=false; continue
          fi
          ;;
      esac
      case "$kw" in
        lint-makefile)
          if [[ -n "${CONF_LINT_MAKEFILE[$name]}" ]]; then
            err "${where}: lint-makefile set more than once"
            ok=false
          elif ! conf_path_ok "$val"; then
            err "${where}: lint-makefile must be a relative path inside the repo: ${val}"
            ok=false
          else
            CONF_LINT_MAKEFILE[$name]="$val"
          fi
          ;;
        pin-go|exclude-module)
          if [[ "$val" != "." ]] && ! conf_path_ok "$val"; then
            err "${where}: ${kw} must be '.' or a relative module directory glob: ${val}"
            ok=false
          elif [[ "$kw" == pin-go ]]; then
            conf_append CONF_PIN_GO "$name" "$val"
          else
            conf_append CONF_EXCLUDE_MODULE "$name" "$val"
          fi
          ;;
        exclude-dep)
          conf_append CONF_EXCLUDE_DEP "$name" "$val"
          ;;
        ref)
          if parse_ref "$val"; then
            conf_append CONF_REFS "$name" "$val"
          else
            err "${where}: invalid ref"
            ok=false
          fi
          ;;
        audit-ignore)
          if [[ ! "$val" =~ ^([^|]+)\|([^|]+)\|(.+)$ ]]; then
            err "${where}: audit-ignore must be PATH_GLOB|HIT_GLOB|REASON (use '*' to match any hit): ${val}"
            ok=false
          elif ! conf_path_ok "${BASH_REMATCH[1]}"; then
            err "${where}: audit-ignore PATH_GLOB must be relative to the repo: ${val}"
            ok=false
          else
            conf_append CONF_AUDIT_IGNORE "$name" "$val"
          fi
          ;;
        *)
          err "${where}: unknown keyword '${kw}'"
          ok=false
          ;;
      esac
    done < "$file"
  fi

  if [[ "$ok" != true ]]; then
    CONF_STATE[$name]=invalid
    record_failure "config: ${name} (${file} is invalid; repo skipped)"
    return 1
  fi
  CONF_STATE[$name]=ok
  return 0
}

# Load config for the repos this run uses: all of them for cross-deps and
# all (module exclusions are needed for every repo), otherwise only --repo.
load_repo_confs() {
  validate_target_versions
  local entry name
  for entry in "${REPOS[@]}"; do
    name="$(repo_name "$entry")"
    [[ -d "$(ws)/${name}" ]] || continue
    if [[ -n "$FILTER_REPO" && "$name" != "$FILTER_REPO" \
          && "$SUBCOMMAND" != cross-deps && "$SUBCOMMAND" != all ]]; then
      continue
    fi
    load_repo_conf "$name" || true
  done
}

# Module directory relative to its repo ("." for the root module), from a
# workspace-relative path like "porch/api" or "porch".
module_repo_rel() {
  local rel="$1"
  if [[ "$rel" == */* ]]; then echo "${rel#*/}"; else echo "."; fi
}

# True if workspace-relative module path $1 matches a glob in list $2[repo].
module_in_conf_list() {
  local rel="$1"
  local -n _list="$2"
  local name="${rel%%/*}" in_repo pattern
  in_repo="$(module_repo_rel "$rel")"
  while IFS= read -r pattern; do
    [[ -z "$pattern" ]] && continue
    # shellcheck disable=SC2053
    if [[ "$in_repo" == $pattern ]]; then
      return 0
    fi
  done <<< "${_list[$name]:-}"
  return 1
}
