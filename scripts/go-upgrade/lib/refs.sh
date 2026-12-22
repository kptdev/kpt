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

# Go version references outside go.mod (Dockerfiles, Makefiles, netlify.toml,
# docs). Driven by the "ref" and "audit-ignore" lines of each repo's
# .go-upgrade.conf. Used by the go-version subcommand.
# Sourced by upgrade.sh — do not execute directly.
#
# Per repository, the flow is:
#   1. plan_go_version_refs   — validate every ref and check target images
#                               exist. Nothing is written.
#   2. apply_go_version_refs  — rewrite planned lines, verify each write.
#   3. audit_go_version_refs  — scan tracked files for stale Go version
#                               references that no ref manages.

SEMVER_RE='[0-9]+\.[0-9]+\.[0-9]+'
GO_VER_RE_MINOR='[0-9]+\.[0-9]+'
REF_SEP=$'\x1f'

# Heuristic for the audit. Each alternative ends in a Go version.
GO_VERSION_AUDIT_RE='(golang:[0-9]+\.[0-9]+(\.[0-9]+)?)'
GO_VERSION_AUDIT_RE+='|((^|[^A-Za-z0-9])(GO|GOLANG)(_[A-Z]+)*_VERSION[^0-9A-Za-z_]{1,12}v?[0-9]+\.[0-9]+(\.[0-9]+)?)'
GO_VERSION_AUDIT_RE+='|(version_go[a-z_]*[^0-9A-Za-z_]{1,12}[0-9]+\.[0-9]+(\.[0-9]+)?)'
GO_VERSION_AUDIT_RE+='|(go-version[^0-9A-Za-z_]{1,12}[0-9]+\.[0-9]+(\.[0-9]+)?)'
GO_VERSION_AUDIT_RE+='|(GOTOOLCHAIN[^0-9A-Za-z_]{1,12}go[0-9]+\.[0-9]+(\.[0-9]+)?)'
GO_VERSION_AUDIT_RE+='|((^|[^A-Za-z0-9_])Go (version )?[0-9]+\.[0-9]+(\.[0-9]+)?)'

# Planned rewrites for the current repo (REF_SEP-separated fields).
REF_PLAN=()
declare -A IMAGE_CHECK_CACHE=()

# True if version $1 sorts strictly before version $2.
ver_lt() {
  [[ "$1" != "$2" && "$(printf '%s\n%s\n' "$1" "$2" | sort -V | head -n1)" == "$1" ]]
}

validate_target_versions() {
  if [[ ! "$TARGET_GO_VERSION" =~ ^${SEMVER_RE}$ ]]; then
    err "TARGET_GO_VERSION must be a full version like 1.27.5 (got '${TARGET_GO_VERSION}')"
    exit 1
  fi
  if [[ ! "$TARGET_GOLANGCI_LINT_VERSION" =~ ^${SEMVER_RE}$ ]]; then
    err "TARGET_GOLANGCI_LINT_VERSION must be a full version like 2.16.0 (got '${TARGET_GOLANGCI_LINT_VERSION}')"
    exit 1
  fi
}

# Parse and validate one "ref" value into REF_* globals.
# Format: FILE|KIND|COUNT|PATTERN|IMAGE
parse_ref() {
  local entry="$1"
  local pipes="${entry//[^|]/}"
  if [[ ${#pipes} -ne 4 ]]; then
    err "  ref must have 5 '|'-separated fields (no '|' inside PATTERN): ${entry}"
    return 1
  fi
  IFS='|' read -r REF_FILE REF_KIND REF_COUNT REF_PATTERN REF_IMAGE <<< "$entry"

  if ! conf_path_ok "$REF_FILE"; then
    err "  ref FILE must be a relative path inside the repo: ${entry}"
    return 1
  fi
  case "$REF_KIND" in
    full)  REF_VER_RE="$SEMVER_RE";       REF_TARGET="$TARGET_GO_VERSION" ;;
    minor) REF_VER_RE="$GO_VER_RE_MINOR"; REF_TARGET="${TARGET_GO_VERSION%.*}" ;;
    *) err "  ref KIND must be 'full' or 'minor': ${entry}"; return 1 ;;
  esac
  if [[ ! "$REF_COUNT" =~ ^[1-9][0-9]*$ ]]; then
    err "  ref COUNT must be a positive integer: ${entry}"
    return 1
  fi
  local without="${REF_PATTERN//'{VER}'/}"
  if (( ${#REF_PATTERN} - ${#without} != 5 )); then
    err "  ref PATTERN must contain '{VER}' exactly once: ${entry}"
    return 1
  fi
  if [[ "$REF_PATTERN" == *[\(\)]* ]]; then
    err "  ref PATTERN must not contain '(' or ')': ${entry}"
    return 1
  fi
  if [[ -n "$REF_IMAGE" ]]; then
    without="${REF_IMAGE//'{VER}'/}"
    if (( ${#REF_IMAGE} - ${#without} != 5 )); then
      err "  ref IMAGE must contain '{VER}' exactly once: ${entry}"
      return 1
    fi
  fi

  # Full-line match: group 1 = text before version, 2 = version, 3 = text after.
  local left="${REF_PATTERN%%'{VER}'*}" right="${REF_PATTERN#*'{VER}'}"
  REF_RE="^(${left})(${REF_VER_RE})(${right})\$"
  # [[ =~ ]] returns 2 for an invalid regex.
  local rc=0
  # shellcheck disable=SC2319
  [[ "" =~ $REF_RE ]] || rc=$?
  if [[ $rc -eq 2 ]]; then
    err "  ref PATTERN is not a valid regular expression: ${entry}"
    return 1
  fi
  return 0
}

# Check that $2 (relative to repo dir $1) is a tracked, regular, text file.
check_managed_file() {
  local repo_dir="$1" rel="$2" where="$3"
  local file="${repo_dir}/${rel}"
  if [[ ! -f "$file" || -L "$file" ]]; then
    err "  ${where}: not found (or not a regular file)"
    return 1
  fi
  if ! (cd "$repo_dir" && git --literal-pathspecs ls-files --error-unmatch -- "$rel" >/dev/null 2>&1); then
    err "  ${where}: not tracked by git"
    return 1
  fi
  if ! LC_ALL=C grep -qI '' "$file"; then
    err "  ${where}: empty or binary file"
    return 1
  fi
  return 0
}

# Rewrite every line of $1 matching regex $2 so that group 2 becomes $3
# (groups 1 and 3 are kept). The result must change exactly $4 lines and leave
# exactly $5 matching lines at $3, otherwise the file is left untouched.
# File mode and a missing trailing newline are preserved.
rewrite_version_lines() {
  local file="$1" re="$2" target="$3" expect_changed="$4" expect_total="$5" where="$6"

  local last_nl=true
  if [[ -n "$(tail -c1 "$file")" ]]; then last_nl=false; fi

  # Callers use "|| true", which disables errexit in here, so every step that
  # can fail is checked explicitly.
  local tmp
  if ! tmp="$(mktemp "${file}.go-upgrade.XXXXXX")"; then
    err "  ${where}: cannot create a temporary file"
    record_failure "rewrite: ${where} left unchanged"
    return 1
  fi
  local line lineno=0
  if ! {
    while IFS= read -r line || [[ -n "$line" ]]; do
      lineno=$((lineno + 1))
      if (( lineno > 1 )); then printf '\n'; fi
      if [[ "$line" =~ $re ]]; then
        line="${BASH_REMATCH[1]}${target}${BASH_REMATCH[3]}"
      fi
      printf '%s' "$line"
    done < "$file"
    if [[ "$last_nl" == true && $lineno -gt 0 ]]; then printf '\n'; fi
  } > "$tmp"; then
    rm -f "$tmp"
    err "  ${where}: cannot write the temporary file"
    record_failure "rewrite: ${where} left unchanged"
    return 1
  fi

  local removed added at_target=0
  removed=$(diff "$file" "$tmp" | grep -c '^<' || true)
  added=$(diff "$file" "$tmp" | grep -c '^>' || true)
  while IFS= read -r line || [[ -n "$line" ]]; do
    if [[ "$line" =~ $re && "${BASH_REMATCH[2]}" == "$target" ]]; then
      at_target=$((at_target + 1))
    fi
  done < "$tmp"

  if [[ "$removed" -ne "$expect_changed" || "$added" -ne "$expect_changed" || "$at_target" -ne "$expect_total" ]]; then
    rm -f "$tmp"
    err "  ${where}: verification failed (changed -${removed}/+${added}, expected ${expect_changed}; ${at_target}/${expect_total} at ${target})"
    record_failure "rewrite: ${where} left unchanged"
    return 1
  fi
  # cat preserves the original file's mode and ownership. The write is
  # compared afterwards so a short write (e.g. disk full) is never missed.
  if ! cat "$tmp" > "$file" || ! cmp -s "$tmp" "$file"; then
    rm -f "$tmp"
    err "  ${where}: writing the file failed; it may be incomplete (the next run resets the workspace)"
    record_failure "rewrite: ${where} write failed"
    return 1
  fi
  rm -f "$tmp"
  return 0
}

# Split NAME:TAG into REG_HOST, REG_REPO and REG_TAG (Docker reference rules).
# Only plain, lowercase references are accepted, so nothing but a host, a
# repository path and a tag can reach the registry URL.
split_image_ref() {
  local ref="$1" name first
  REG_TAG="${ref##*:}"
  name="${ref%:*}"
  if [[ "$ref" != *:* || "$REG_TAG" == */* || -z "$REG_TAG" || -z "$name" ]]; then
    return 1
  fi
  [[ "$REG_TAG" =~ ^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$ ]] || return 1
  first="${name%%/*}"
  if [[ "$name" == */* && ( "$first" == *.* || "$first" == *:* || "$first" == localhost ) ]]; then
    REG_HOST="$first"
    REG_REPO="${name#*/}"
  else
    REG_HOST="docker.io"
    REG_REPO="$name"
  fi
  if [[ "$REG_HOST" == docker.io || "$REG_HOST" == index.docker.io ]]; then
    REG_HOST="registry-1.docker.io"
    if [[ "$REG_REPO" != */* ]]; then REG_REPO="library/${REG_REPO}"; fi
  fi
  [[ "$REG_HOST" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?$ ]] || return 1
  [[ "$REG_REPO" =~ ^[a-z0-9]+([._/-][a-z0-9]+)*$ ]] || return 1
  return 0
}

# HEAD a manifest URL. Prints the HTTP status (000 on network error) and
# writes response headers to $3.
registry_head() {
  local url="$1" token="$2" hdr_file="$3" code
  local args=(--proto '=https' -sS -I -o /dev/null -D "$hdr_file" -w '%{http_code}' --max-time 30
    -H 'Accept: application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json')
  if [[ -n "$token" ]]; then args+=(-H "Authorization: Bearer ${token}"); fi
  code=$(curl "${args[@]}" -- "$url" </dev/null 2>/dev/null) || true
  echo "${code:-000}"
}

# Check an image tag with registry v2 HEAD requests (anonymous token flow).
# Returns 0 = exists, 1 = tag not found, 3 = could not verify (REG_STATUS set).
registry_image_status() {
  local img="$1"
  REG_STATUS=""
  if ! split_image_ref "$img"; then
    REG_STATUS="invalid image reference"
    return 3
  fi
  local url="https://${REG_HOST}/v2/${REG_REPO}/manifests/${REG_TAG}"
  local hdr code
  hdr="$(mktemp)"
  code=$(registry_head "$url" "" "$hdr")

  if [[ "$code" == 401 ]]; then
    local auth realm="" service="" scope="" token=""
    auth=$(grep -i '^www-authenticate:' "$hdr" | head -n1 | tr -d '\r') || true
    [[ "$auth" =~ realm=\"([^\"]+)\" ]] && realm="${BASH_REMATCH[1]}"
    [[ "$auth" =~ service=\"([^\"]+)\" ]] && service="${BASH_REMATCH[1]}"
    [[ "$auth" =~ scope=\"([^\"]+)\" ]] && scope="${BASH_REMATCH[1]}"
    if [[ ! "$realm" =~ ^https://[A-Za-z0-9.-]+(:[0-9]{1,5})?(/[^[:space:]]*)?$ ]]; then
      rm -f "$hdr"
      REG_STATUS="HTTP 401 without a usable https token realm"
      return 3
    fi
    [[ -z "$scope" ]] && scope="repository:${REG_REPO}:pull"
    token=$(curl --proto '=https' -sS --max-time 30 -G \
      ${service:+--data-urlencode "service=${service}"} \
      --data-urlencode "scope=${scope}" -- "$realm" </dev/null 2>/dev/null \
      | jq -r '.token // .access_token // empty' 2>/dev/null) || true
    if [[ -z "$token" ]]; then
      rm -f "$hdr"
      REG_STATUS="could not get an anonymous token from ${realm}"
      return 3
    fi
    code=$(registry_head "$url" "$token" "$hdr")
  fi
  rm -f "$hdr"

  case "$code" in
    200) return 0 ;;
    404) return 1 ;;
    429) REG_STATUS="HTTP 429 rate limited by ${REG_HOST}; retry later, or check the tag manually and set GO_VERSION_SKIP_IMAGE_CHECK=true" ; return 3 ;;
    000) REG_STATUS="network error" ; return 3 ;;
    *)   REG_STATUS="HTTP ${code}" ; return 3 ;;
  esac
}

# Fail-safe: anything other than a confirmed existing tag fails the check.
check_image() {
  local img="$1" rc
  if [[ -n "${IMAGE_CHECK_CACHE[$img]:-}" ]]; then
    return "${IMAGE_CHECK_CACHE[$img]}"
  fi
  if [[ "${GO_VERSION_SKIP_IMAGE_CHECK:-false}" == true ]]; then
    warn "    image check skipped (GO_VERSION_SKIP_IMAGE_CHECK=true): ${img}"
    IMAGE_CHECK_CACHE[$img]=0
    return 0
  fi
  if ! command -v curl >/dev/null 2>&1 || ! command -v jq >/dev/null 2>&1; then
    err "    cannot check image ${img}: curl and jq are required (or set GO_VERSION_SKIP_IMAGE_CHECK=true)"
    return 1
  fi
  rc=0
  registry_image_status "$img" || rc=$?
  case "$rc" in
    0) log "    image exists: ${img}" ;;
    1) err "    image tag not found in registry: ${img}" ;;
    *) err "    could not verify image ${img}: ${REG_STATUS}" ;;
  esac
  [[ $rc -ne 0 ]] && rc=1
  IMAGE_CHECK_CACHE[$img]=$rc
  return "$rc"
}

# Validate all refs for a repo and fill REF_PLAN. Writes nothing.
# Returns non-zero (after record_failure) if any ref is invalid.
plan_go_version_refs() {
  local name="$1"
  local repo_dir
  repo_dir="$(ws)/${name}"
  REF_PLAN=()
  local ok=true
  declare -A claimed=()

  local entry
  while IFS= read -r entry; do
    [[ -z "$entry" ]] && continue
    if ! parse_ref "$entry"; then ok=false; continue; fi

    local file="${repo_dir}/${REF_FILE}"
    local where="${name}/${REF_FILE}"
    check_managed_file "$repo_dir" "$REF_FILE" "$where" || { ok=false; continue; }

    local line lineno=0 matches=0 stale=0 cur
    while IFS= read -r line || [[ -n "$line" ]]; do
      lineno=$((lineno + 1))
      [[ "$line" =~ $REF_RE ]] || continue
      matches=$((matches + 1))
      local before="${BASH_REMATCH[1]}" after="${BASH_REMATCH[3]:-}"
      cur="${BASH_REMATCH[2]}"
      # The pattern must split the line into before/version/after. A pattern
      # like "[{VER}" would swallow the version group into a bracket.
      if [[ ! "$cur" =~ ^${REF_VER_RE}$ || "${before}${cur}${after}" != "$line" ]]; then
        err "  ${where}:${lineno}: PATTERN does not isolate the version (matched '${cur}')"
        ok=false; continue
      fi
      if [[ -n "${claimed[${REF_FILE}:${lineno}]:-}" ]]; then
        err "  ${where}:${lineno}: line matched by more than one ref"
        ok=false
      fi
      claimed[${REF_FILE}:${lineno}]=1
      if ver_lt "$REF_TARGET" "$cur"; then
        err "  ${where}:${lineno}: ${cur} is newer than target ${REF_TARGET}; refusing to downgrade"
        ok=false
      elif [[ "$cur" != "$REF_TARGET" ]]; then
        stale=$((stale + 1))
        log "  ${where}:${lineno}: ${cur} → ${REF_TARGET}"
      fi
    done < "$file"

    if [[ $matches -ne $REF_COUNT ]]; then
      err "  ${where}: expected ${REF_COUNT} line(s) matching '${REF_PATTERN}', found ${matches}"
      err "    The file has changed; update the ref in ${name}/${REPO_CONF_FILE}"
      ok=false; continue
    fi
    [[ $stale -eq 0 ]] && continue

    if [[ -n "$REF_IMAGE" ]]; then
      local img="${REF_IMAGE//'{VER}'/$REF_TARGET}"
      check_image "$img" || { ok=false; continue; }
    fi
    REF_PLAN+=("${REF_FILE}${REF_SEP}${REF_RE}${REF_SEP}${REF_TARGET}${REF_SEP}${stale}${REF_SEP}${REF_COUNT}")
  done <<< "${CONF_REFS[$name]:-}"

  if [[ "$ok" != true ]]; then
    REF_PLAN=()
    record_failure "go version refs: ${name} (no files changed in this repo)"
    return 1
  fi
  return 0
}

apply_go_version_refs() {
  local name="$1"
  local repo_dir
  repo_dir="$(ws)/${name}"
  local item rel re target stale count
  for item in "${REF_PLAN[@]+"${REF_PLAN[@]}"}"; do
    IFS="$REF_SEP" read -r rel re target stale count <<< "$item"
    rewrite_version_lines "${repo_dir}/${rel}" "$re" "$target" "$stale" "$count" "${name}/${rel}" || true
  done
}

# Print the reason if (path, hit text) matches an audit-ignore line.
audit_ignore_reason() {
  local name="$1" path="$2" text="$3" entry path_glob hit_glob reason
  while IFS= read -r entry; do
    [[ -z "$entry" ]] && continue
    path_glob="${entry%%|*}"
    entry="${entry#*|}"
    hit_glob="${entry%%|*}"
    reason="${entry#*|}"
    # shellcheck disable=SC2053
    if [[ "$path" == $path_glob && "$text" == $hit_glob ]]; then
      echo "$reason"
      return 0
    fi
  done <<< "${CONF_AUDIT_IGNORE[$name]:-}"
  return 1
}

# Scan tracked files for Go version references older than the target that
# no ref manages. Fails on any hit that no audit-ignore line covers.
audit_go_version_refs() {
  local name="$1"
  local repo_dir
  repo_dir="$(ws)/${name}"
  local hits rc=0
  hits=$(cd "$repo_dir" && git --no-pager grep -nIoE "$GO_VERSION_AUDIT_RE" -- . \
    ':(exclude)*go.mod' ':(exclude)*go.sum' ":(exclude)${REPO_CONF_FILE}" \
    ':(exclude)**/vendor/**' ':(exclude)**/testdata/**') || rc=$?
  if [[ $rc -gt 1 ]]; then
    record_failure "go version audit: git grep failed in ${name}"
    return 1
  fi
  [[ -z "$hits" ]] && return 0

  local target_minor="${TARGET_GO_VERSION%.*}"
  local unmanaged=0 hit path lineno text ver reason
  while IFS= read -r hit; do
    if [[ ! "$hit" =~ ^([^:]+):([0-9]+):(.*)$ ]]; then
      err "  audit: cannot parse git grep output: ${hit}"
      unmanaged=$((unmanaged + 1)); continue
    fi
    path="${BASH_REMATCH[1]}" lineno="${BASH_REMATCH[2]}" text="${BASH_REMATCH[3]}"
    text="${text#[!A-Za-z0-9]}"  # drop the word-boundary character
    [[ "$text" =~ ([0-9]+\.[0-9]+(\.[0-9]+)?)$ ]] || continue
    ver="${BASH_REMATCH[1]}"
    if [[ -n "${BASH_REMATCH[2]}" ]]; then
      ver_lt "$ver" "$TARGET_GO_VERSION" || continue
    else
      ver_lt "$ver" "$target_minor" || continue
    fi
    if reason="$(audit_ignore_reason "$name" "$path" "$text")"; then
      warn "  manual follow-up: ${name}/${path}:${lineno}: ${text} (${reason})"
    else
      err "  unmanaged stale Go version: ${name}/${path}:${lineno}: ${text}"
      unmanaged=$((unmanaged + 1))
    fi
  done <<< "$hits"

  if [[ $unmanaged -gt 0 ]]; then
    err "  Add a 'ref' or 'audit-ignore' line to ${name}/${REPO_CONF_FILE}"
    record_failure "go version audit: ${unmanaged} unmanaged stale reference(s) in ${name}"
    return 1
  fi
  return 0
}
