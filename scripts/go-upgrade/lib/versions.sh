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

# Version upgrade subcommands: go-version, lint-version.
# Sourced by upgrade.sh — do not execute directly.

# --- golangci-lint version (lint-makefile in .go-upgrade.conf) ---

# The one supported definition form, e.g. "GOLANGCI_LINT_VERSION ?= 2.12.2".
# Groups: 1 = before version, 2 = version, 3 = after.
LINT_DEF_RE='^(GOLANGCI_LINT_VERSION[[:space:]]*[:?]?=[[:space:]]*)([0-9]+\.[0-9]+\.[0-9]+)([[:space:]]*)$'
# Any assignment to the variable, in any form. Must match the same lines.
LINT_ANY_RE='^[[:space:]]*((export|override)[[:space:]]+)*GOLANGCI_LINT_VERSION[[:space:]]*([:?+!]|::)?='

LINT_PLAN=""

# Validate the lint Makefile and decide whether it needs a bump. Writes nothing.
# Returns non-zero (after record_failure) if the Makefile is not as expected.
plan_lint_version() {
  local name="$1"
  LINT_PLAN=""
  local rel="${CONF_LINT_MAKEFILE[$name]:-}"
  if [[ -z "$rel" ]]; then
    warn "  ${name}: no lint-makefile in ${REPO_CONF_FILE}; golangci-lint not managed"
    return 0
  fi
  local repo_dir
  repo_dir="$(ws)/${name}"
  local file="${repo_dir}/${rel}"
  local where="${name}/${rel}"
  if ! check_managed_file "$repo_dir" "$rel" "$where"; then
    record_failure "golangci-lint: ${name} (${rel} unusable)"
    return 1
  fi

  local line lineno=0 strict=0 any=0 cur="" cur_line=0
  while IFS= read -r line || [[ -n "$line" ]]; do
    lineno=$((lineno + 1))
    [[ "$line" =~ $LINT_ANY_RE ]] && any=$((any + 1))
    if [[ "$line" =~ $LINT_DEF_RE ]]; then
      strict=$((strict + 1))
      cur="${BASH_REMATCH[2]}"
      cur_line=$lineno
    fi
  done < "$file"

  if [[ $any -ne 1 || $strict -ne 1 ]]; then
    err "  ${where}: expected exactly one 'GOLANGCI_LINT_VERSION [:?]= X.Y.Z' line, found ${strict} (and ${any} assignment(s) in any form)"
    record_failure "golangci-lint: ${name} (${rel} not in the expected form)"
    return 1
  fi
  if ver_lt "$TARGET_GOLANGCI_LINT_VERSION" "$cur"; then
    err "  ${where}:${cur_line}: golangci-lint ${cur} is newer than target ${TARGET_GOLANGCI_LINT_VERSION}; refusing to downgrade"
    record_failure "golangci-lint: ${name} (downgrade refused)"
    return 1
  fi
  if [[ "$cur" == "$TARGET_GOLANGCI_LINT_VERSION" ]]; then
    log "  ${where}: golangci-lint already at ${cur}"
    return 0
  fi
  log "  ${where}:${cur_line}: golangci-lint ${cur} → ${TARGET_GOLANGCI_LINT_VERSION}"
  LINT_PLAN="$rel"
  return 0
}

apply_lint_version() {
  local name="$1"
  [[ -z "$LINT_PLAN" ]] && return 0
  rewrite_version_lines "$(ws)/${name}/${LINT_PLAN}" "$LINT_DEF_RE" \
    "$TARGET_GOLANGCI_LINT_VERSION" 1 1 "${name}/${LINT_PLAN}" || true
}

# --- go directive in go.mod ---

# Groups: 1 = "go ", 2 = version, 3 = nothing (rewrite_version_lines needs 3).
# ERE has no non-capturing groups, so the version is matched loosely here and
# checked strictly in plan_go_mods.
GOMOD_GO_RE='^(go[[:space:]]+)([0-9]+\.[0-9]+[.0-9]*)()$'
GOMOD_PLAN=()

# Decide which go.mod files to bump. Writes nothing. Each non-pinned module
# must have exactly one "go X.Y[.Z]" line that is not newer than the target.
plan_go_mods() {
  local modules="$1" mod_abs rel gomod line count cur ok=true
  GOMOD_PLAN=()
  while IFS= read -r mod_abs; do
    [[ -z "$mod_abs" ]] && continue
    rel="$(rel_path "$mod_abs")"
    if is_go_version_pinned "$rel"; then
      log "  ${rel}: go directive pinned, skipping"
      continue
    fi
    gomod="${mod_abs}/go.mod"
    count=0 cur=""
    while IFS= read -r line || [[ -n "$line" ]]; do
      if [[ "$line" =~ $GOMOD_GO_RE ]]; then
        count=$((count + 1))
        cur="${BASH_REMATCH[2]}"
      fi
    done < "$gomod"
    if [[ $count -ne 1 || ! "$cur" =~ ^[0-9]+\.[0-9]+(\.[0-9]+)?$ ]]; then
      err "  ${rel}/go.mod: expected exactly one 'go X.Y[.Z]' line, found ${count}${cur:+ (last: go ${cur})}"
      ok=false; continue
    fi
    if ver_lt "$TARGET_GO_VERSION" "$cur"; then
      err "  ${rel}/go.mod: go ${cur} is newer than target ${TARGET_GO_VERSION}; refusing to downgrade"
      ok=false; continue
    fi
    [[ "$cur" == "$TARGET_GO_VERSION" ]] && continue
    log "  ${rel}: ${cur} → ${TARGET_GO_VERSION}"
    GOMOD_PLAN+=("$gomod")
  done <<< "$modules"
  if [[ "$ok" != true ]]; then
    GOMOD_PLAN=()
    record_failure "go.mod: unexpected go directive"
    return 1
  fi
  return 0
}

apply_go_mods() {
  local gomod
  for gomod in "${GOMOD_PLAN[@]+"${GOMOD_PLAN[@]}"}"; do
    rewrite_version_lines "$gomod" "$GOMOD_GO_RE" "$TARGET_GO_VERSION" 1 1 "$(rel_path "$gomod")" || true
  done
}

# --- Subcommand: go-version ---
# Bumps go.mod files, the repo's "ref" lines and golangci-lint together:
# a Go release usually needs a golangci-lint release that supports it.
cmd_go_version() {
  log "=== Upgrading Go to ${TARGET_GO_VERSION} (golangci-lint ${TARGET_GOLANGCI_LINT_VERSION}) ==="

  while IFS= read -r entry; do
    local name
    name="$(repo_name "$entry")"
    step "Repository: ${name}"

    local modules
    modules="$(discover_modules "$entry")"

    # Validate everything first so a bad entry, an unexpected file or a
    # missing image leaves the repo untouched.
    step "  plan: go.mod files, Go version references and golangci-lint"
    local planned=true
    plan_go_mods "$modules" || planned=false
    plan_go_version_refs "$name" || planned=false
    plan_lint_version "$name" || planned=false
    if [[ "$planned" != true ]]; then
      err "  ${name}: skipped, no files changed"
      continue
    fi

    apply_go_mods
    apply_go_version_refs "$name"
    apply_lint_version "$name"

    while IFS= read -r mod_abs; do
      [[ -z "$mod_abs" ]] && continue
      step "  verify: $(rel_path "$mod_abs")"
      verify_module "$mod_abs" || true
    done <<< "$modules"

    step "  audit: Go version references"
    audit_go_version_refs "$name" || true
  done < <(active_repos)
}

# --- Subcommand: lint-version ---
cmd_lint_version() {
  log "=== Upgrading golangci-lint version to ${TARGET_GOLANGCI_LINT_VERSION} ==="

  while IFS= read -r entry; do
    local name
    name="$(repo_name "$entry")"
    step "Repository: ${name}"
    plan_lint_version "$name" || continue
    apply_lint_version "$name"
  done < <(active_repos)
}

# --- Subcommand: generate-docs ---
cmd_generate_docs() {
  log "=== Generating catalog documentation ==="

  local catalog_dir="$(ws)/krm-functions-catalog"

  if [[ ! -d "$catalog_dir" ]]; then
    record_failure "generate-docs: krm-functions-catalog not found in workspace"
    return
  fi

  # Respect --repo filter: skip if filtering to a different repo
  if [[ -n "$FILTER_REPO" && "$FILTER_REPO" != "krm-functions-catalog" ]]; then
    log "  skipped: generate-docs only applies to krm-functions-catalog"
    return
  fi

  if ! (cd "$catalog_dir" && make generate-docs 2>&1); then
    record_failure "generate-docs: make generate-docs failed"
    return
  fi

  log "  Done."
}
