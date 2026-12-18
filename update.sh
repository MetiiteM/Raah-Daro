#!/usr/bin/env bash
set -euo pipefail

# Raah-Daro Authenticated Updater
# Default mode (`artifact`): downloads release over HTTPS, verifies SHA-256 and Ed25519
# signature using the existing trusted `raah-daro update verify` / `update apply` logic
# (internal/update) with automatic rollback on health-check failure.
# Optional mode (`source`): updates from an HTTPS/SSH git remote ONLY to a cryptographically
# signed git tag verified with `git verify-tag` (never `git reset --hard`, never `git://`).

PROJECT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CONFIG_FILE="${RAAH_DARO_UPDATE_CONF:-/etc/raah-daro/update.env}"

trim_quotes() {
    local v="$1"
    v="${v#"${v%%[![:space:]]*}"}"
    v="${v%"${v##*[![:space:]]}"}"
    if [[ "$v" == \"*\" && "$v" == *\" ]] || [[ "$v" == \'*\' && "$v" == *\' ]]; then
        v="${v:1:${#v}-2}"
    fi
    printf '%s' "$v"
}

load_update_config() {
    local cfg="$1"
    [ -r "$cfg" ] || return 0
    local line key val
    while IFS= read -r line || [ -n "$line" ]; do
        line="${line#"${line%%[![:space:]]*}"}"
        [[ -z "$line" || "$line" == \#* ]] && continue
        [[ "$line" == *=* ]] || continue
        key="${line%%=*}"
        val="$(trim_quotes "${line#*=}")"
        case "$key" in
            RAAH_DARO_UPDATE_MODE|RAAH_DARO_RELEASE_URL|RAAH_DARO_VERSION|RAAH_DARO_SIGNING_PUBKEY|RAAH_DARO_SIGNER_FINGERPRINT|RAAH_DARO_EXPECTED_SHA256|RAAH_DARO_GIT_URL|RAAH_DARO_TARGET_BIN|RAAH_DARO_DATA_DIR)
                if [ -z "${!key:-}" ]; then
                    printf -v "$key" '%s' "$val"
                fi
                ;;
        esac
    done < "$cfg"
}

load_update_config "$CONFIG_FILE"

MODE="${RAAH_DARO_UPDATE_MODE:-artifact}"
RELEASE_URL="${RAAH_DARO_RELEASE_URL:-}"
VERSION="${RAAH_DARO_VERSION:-}"
SIGNING_PUBKEY="${RAAH_DARO_SIGNING_PUBKEY:-/etc/raah-daro/release-signing.pub}"
SIGNER_FINGERPRINT="${RAAH_DARO_SIGNER_FINGERPRINT:-}"
EXPECTED_SHA256="${RAAH_DARO_EXPECTED_SHA256:-}"
GIT_URL="${RAAH_DARO_GIT_URL:-}"
TARGET_BIN="${RAAH_DARO_TARGET_BIN:-/usr/local/bin/raah-daro}"
DATA_DIR="${RAAH_DARO_DATA_DIR:-/var/lib/raah-daro}"
ARG_URL=""
DRY_RUN=0

usage() {
    cat <<'EOF'
Raah-Daro Authenticated Updater

Usage:
  ./update.sh [options]

Options:
  --mode <artifact|source>   Update mode (default: artifact)
                               artifact: download signed release over HTTPS & apply via `raah-daro update apply`
                               source:   fetch and verify a cryptographically signed git tag, then build offline
  --url <https://...>        HTTPS release base URL (artifact mode) or HTTPS/SSH git URL (source mode)
  --version, --ref <tag>     Target release version or signed git tag (e.g. v0.8.1)
  --pub <path>               Local trusted Ed25519 public key PEM (artifact mode)
  --fingerprint <hex64>      Optional pinned Ed25519 SPKI SHA-256 fingerprint (artifact mode)
  --target-bin <path>        Installed binary path (default: /usr/local/bin/raah-daro)
  --dir <path>               Node state directory (default: /var/lib/raah-daro)
  --dry-run                  Verify signatures and checksums without modifying installed binary
  -h, --help                 Show this help message

Configuration defaults may also be set in /etc/raah-daro/update.env (or RAAH_DARO_UPDATE_CONF).
EOF
}

fail() {
    echo "Error: $*" >&2
    exit 1
}

while [ "$#" -gt 0 ]; do
    case "$1" in
        --mode)
            [ "$#" -ge 2 ] || fail "--mode requires an argument"
            MODE="$2"; shift 2 ;;
        --url)
            [ "$#" -ge 2 ] || fail "--url requires an argument"
            ARG_URL="$2"
            shift 2 ;;
        --version|--ref)
            [ "$#" -ge 2 ] || fail "$1 requires an argument"
            VERSION="$2"; shift 2 ;;
        --pub)
            [ "$#" -ge 2 ] || fail "--pub requires an argument"
            SIGNING_PUBKEY="$2"; shift 2 ;;
        --fingerprint)
            [ "$#" -ge 2 ] || fail "--fingerprint requires an argument"
            SIGNER_FINGERPRINT="$2"; shift 2 ;;
        --target-bin)
            [ "$#" -ge 2 ] || fail "--target-bin requires an argument"
            TARGET_BIN="$2"; shift 2 ;;
        --dir)
            [ "$#" -ge 2 ] || fail "--dir requires an argument"
            DATA_DIR="$2"; shift 2 ;;
        --dry-run)
            DRY_RUN=1; shift ;;
        -h|--help)
            usage; exit 0 ;;
        *)
            fail "Unknown argument: $1" ;;
    esac
done

if [ -n "${ARG_URL}" ]; then
    if [ "${MODE}" = "source" ]; then
        GIT_URL="${ARG_URL}"
    else
        RELEASE_URL="${ARG_URL}"
    fi
fi

download_https() {
    local url="$1"
    local dest="$2"
    if command -v curl >/dev/null 2>&1; then
        curl --proto '=https' --tlsv1.2 -fsSL "${url}" -o "${dest}"
    elif command -v wget >/dev/null 2>&1; then
        wget --https-only --secure-protocol=TLSv1_2 -qO "${dest}" "${url}"
    else
        fail "Neither curl nor wget was found on this host."
    fi
}

restart_active_services() {
    if ! command -v systemctl >/dev/null 2>&1; then
        return 0
    fi
    if systemctl is-active --quiet raah-daro 2>/dev/null; then
        echo "• Restarting raah-daro service..."
        systemctl restart raah-daro
    fi
    if systemctl is-active --quiet raah-daro-panel 2>/dev/null; then
        echo "• Restarting raah-daro-panel service..."
        systemctl restart raah-daro-panel
    fi
    if systemctl is-active --quiet raah-daro-bot 2>/dev/null; then
        echo "• Restarting raah-daro-bot service..."
        systemctl restart raah-daro-bot
    fi
}

run_artifact_update() {
    [ -n "${RELEASE_URL}" ] \
        || fail "RAAH_DARO_RELEASE_URL (--url) is required. Configure an https:// release endpoint in ${CONFIG_FILE} or environment."
    case "${RELEASE_URL}" in
        https://*)
            RELEASE_URL="${RELEASE_URL%/}"
            ;;
        *)
            fail "Refusing insecure release URL '${RELEASE_URL}'. Only https:// URLs are permitted."
            ;;
    esac

    [ -n "${VERSION}" ] \
        || fail "RAAH_DARO_VERSION (--version) is required."
    if [[ ! "${VERSION}" =~ ^[A-Za-z0-9._-]+$ ]]; then
        fail "Invalid version '${VERSION}'."
    fi

    [ -x "${TARGET_BIN}" ] \
        || fail "Existing trusted binary not found or not executable at '${TARGET_BIN}'. Cannot run verified update."
    [ -r "${SIGNING_PUBKEY}" ] \
        || fail "Trusted Ed25519 signing public key not found or unreadable at '${SIGNING_PUBKEY}'."

    if [ -n "${EXPECTED_SHA256}" ]; then
        EXPECTED_SHA256="$(printf '%s' "${EXPECTED_SHA256}" | tr '[:upper:]' '[:lower:]')"
        [[ "${EXPECTED_SHA256}" =~ ^[0-9a-f]{64}$ ]] \
            || fail "Invalid RAAH_DARO_EXPECTED_SHA256: must be 64 hex characters."
    fi

    command -v sha256sum >/dev/null 2>&1 || fail "sha256sum is required."

    local arch pkg_arch
    arch="$(uname -m)"
    case "${arch}" in
        x86_64|amd64) pkg_arch="amd64" ;;
        aarch64|arm64) pkg_arch="arm64" ;;
        *) fail "Unsupported architecture: ${arch}" ;;
    esac

    local tarball="raah-daro-${VERSION}-linux-${pkg_arch}.tar.gz"
    local sha_file="${tarball}.sha256"
    local manifest_url="${RELEASE_URL}/raah-daro-${VERSION}-linux-${pkg_arch}.manifest.json"

    TEMP_DIR="$(mktemp -d /tmp/raah-daro-update.XXXXXX)"
    cleanup() {
        rm -rf "${TEMP_DIR}"
    }
    trap cleanup EXIT INT TERM

    echo "• Downloading ${tarball} over HTTPS from ${RELEASE_URL}..."
    download_https "${RELEASE_URL}/${tarball}" "${TEMP_DIR}/${tarball}" \
        || fail "Failed to download ${RELEASE_URL}/${tarball}."
    download_https "${RELEASE_URL}/${sha_file}" "${TEMP_DIR}/${sha_file}" \
        || fail "Failed to download ${RELEASE_URL}/${sha_file}. Refusing unverified update."

    echo "• Verifying archive SHA-256 checksum..."
    local actual_sha expected_file_sha
    actual_sha="$(sha256sum "${TEMP_DIR}/${tarball}" | awk '{print tolower($1)}')"
    expected_file_sha="$(awk -v target="${tarball}" '($2 == target || $2 == ("*" target)) { print tolower($1); exit }' "${TEMP_DIR}/${sha_file}")"
    if [[ ! "${expected_file_sha}" =~ ^[0-9a-f]{64}$ ]]; then
        fail "Checksum file ${sha_file} does not contain a valid SHA-256 entry for ${tarball}."
    fi
    if [ "${actual_sha}" != "${expected_file_sha}" ]; then
        fail "SHA-256 mismatch for ${tarball} (got ${actual_sha}, expected ${expected_file_sha}). Target binary untouched."
    fi
    if [ -n "${EXPECTED_SHA256}" ] && [ "${actual_sha}" != "${EXPECTED_SHA256}" ]; then
        fail "Pinned SHA-256 mismatch for ${tarball} (got ${actual_sha}, pinned ${EXPECTED_SHA256}). Target binary untouched."
    fi

    local extract_dir="${TEMP_DIR}/extract"
    mkdir -p "${extract_dir}"
    tar -xzf "${TEMP_DIR}/${tarball}" -C "${extract_dir}"

    local candidate_bin=""
    local manifest_file=""
    if [ -f "${extract_dir}/raah-daro" ]; then
        candidate_bin="${extract_dir}/raah-daro"
    else
        candidate_bin="$(find "${extract_dir}" -maxdepth 3 -type f -path '*/bin/raah-daro' | head -n 1 || true)"
    fi
    [ -n "${candidate_bin}" ] && [ -f "${candidate_bin}" ] \
        || fail "Archive ${tarball} does not contain a raah-daro binary. Target binary untouched."
    chmod 0755 "${candidate_bin}"

    for cand in \
        "${extract_dir}/release-manifest.json" \
        "${extract_dir}/raah-daro.manifest.json" \
        "$(find "${extract_dir}" -maxdepth 2 -type f -name 'release-manifest.json' | head -n 1 || true)"; do
        if [ -n "${cand}" ] && [ -f "${cand}" ]; then
            manifest_file="${cand}"
            break
        fi
    done
    if [ -z "${manifest_file}" ]; then
        manifest_file="${TEMP_DIR}/release-manifest.json"
        download_https "${manifest_url}" "${manifest_file}" \
            || fail "Signed release manifest not found in archive or at ${manifest_url}. Target binary untouched."
    fi

    local verify_args=(
        update verify
        --bin "${candidate_bin}"
        --manifest "${manifest_file}"
        --pub "${SIGNING_PUBKEY}"
    )
    if [ -n "${SIGNER_FINGERPRINT}" ]; then
        verify_args+=(--fingerprint "${SIGNER_FINGERPRINT}")
    fi

    echo "• Verifying Ed25519 signature and binary SHA-256 via internal/update..."
    if ! "${TARGET_BIN}" "${verify_args[@]}"; then
        fail "Ed25519 signature verification failed. Target binary ${TARGET_BIN} left untouched."
    fi

    local apply_args=(
        update apply
        --bin "${candidate_bin}"
        --manifest "${manifest_file}"
        --pub "${SIGNING_PUBKEY}"
        --target-bin "${TARGET_BIN}"
        --yes
    )
    if [ -n "${SIGNER_FINGERPRINT}" ]; then
        apply_args+=(--fingerprint "${SIGNER_FINGERPRINT}")
    fi
    if [ -d "${DATA_DIR}" ]; then
        apply_args+=(--dir "${DATA_DIR}")
    fi
    if [ "${DRY_RUN}" -eq 1 ]; then
        apply_args+=(--dry-run)
    elif command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet raah-daro 2>/dev/null; then
        apply_args+=(--health-cmd "systemctl restart raah-daro && systemctl is-active --quiet raah-daro")
        apply_args+=(--rollback-cmd "systemctl restart raah-daro")
    fi

    echo "• Applying verified update atomically via internal/update..."
    if ! "${TARGET_BIN}" "${apply_args[@]}"; then
        fail "Atomic update application failed (if a swap occurred, internal/update rolled back automatically)."
    fi

    if [ "${DRY_RUN}" -eq 0 ] && command -v systemctl >/dev/null 2>&1; then
        if systemctl is-active --quiet raah-daro-panel 2>/dev/null; then
            echo "• Restarting raah-daro-panel service..."
            systemctl restart raah-daro-panel
        fi
        if systemctl is-active --quiet raah-daro-bot 2>/dev/null; then
            echo "• Restarting raah-daro-bot service..."
            systemctl restart raah-daro-bot
        fi
    fi

    echo "✔ Verified update completed (${TARGET_BIN}: $("${TARGET_BIN}" version 2>/dev/null || echo 'unknown'))."
}

run_source_update() {
    cd "${PROJECT_DIR}"

    git rev-parse --is-inside-work-tree >/dev/null 2>&1 \
        || fail "Source mode must be run inside a Raah-Daro git repository."

    [ -n "${VERSION}" ] \
        || fail "Source mode requires an explicit signed git tag via --ref <tag> or RAAH_DARO_VERSION."
    if [[ ! "${VERSION}" =~ ^[A-Za-z0-9._/-]+$ ]]; then
        fail "Invalid tag ref '${VERSION}'."
    fi

    if [ -z "${GIT_URL}" ]; then
        GIT_URL="$(git remote get-url origin 2>/dev/null || true)"
    fi
    [ -n "${GIT_URL}" ] \
        || fail "No git remote configured. Set RAAH_DARO_GIT_URL (--url) to an https:// or ssh:// repository."

    case "${GIT_URL}" in
        https://*|ssh://*|git@*:*)
            ;;
        *)
            fail "Refusing unencrypted/unauthenticated git remote '${GIT_URL}'. Only https:// or ssh:// remotes are permitted."
            ;;
    esac

    if [ -n "$(git status --porcelain)" ]; then
        fail "Working tree has uncommitted changes. Clean or stash changes before running source update."
    fi

    echo "• Fetching tag '${VERSION}' from ${GIT_URL}..."
    git fetch --no-tags -- "${GIT_URL}" "refs/tags/${VERSION}:refs/tags/${VERSION}" \
        || fail "Failed to fetch tag '${VERSION}' from ${GIT_URL}."

    echo "• Verifying cryptographic signature on tag '${VERSION}'..."
    if ! git verify-tag "${VERSION}"; then
        fail "Cryptographic signature verification failed for git tag '${VERSION}'. Refusing to check out or build unverified source."
    fi

    if [ "${DRY_RUN}" -eq 1 ]; then
        echo "✔ [Dry Run] Tag '${VERSION}' signature verified. Working tree and binary untouched."
        exit 0
    fi

    echo "• Checking out verified tag '${VERSION}' (detached HEAD)..."
    git checkout --detach "refs/tags/${VERSION}"

    command -v go >/dev/null 2>&1 && command -v make >/dev/null 2>&1 \
        || fail "Both 'go' and 'make' are required for source-mode updates."

    echo "• Building binary from verified source..."
    make build
    [ -x "${PROJECT_DIR}/bin/raah-daro" ] \
        || fail "Build succeeded without producing ${PROJECT_DIR}/bin/raah-daro."

    "${PROJECT_DIR}/bin/raah-daro" version >/dev/null \
        || fail "Newly built binary failed version smoke check. Target binary untouched."

    local target_dir staged_path bak_path
    target_dir="$(dirname "${TARGET_BIN}")"
    staged_path="${TARGET_BIN}.new.$$"
    bak_path="${TARGET_BIN}.bak"

    if [ -f "${TARGET_BIN}" ]; then
        install -m 0700 "${TARGET_BIN}" "${bak_path}"
    fi
    install -m 0755 "${PROJECT_DIR}/bin/raah-daro" "${staged_path}"
    mv -f "${staged_path}" "${TARGET_BIN}"

    restart_active_services
    echo "✔ Verified source update installed (${TARGET_BIN}: $("${TARGET_BIN}" version 2>/dev/null || echo 'unknown'))."
}

case "${MODE}" in
    artifact)
        run_artifact_update
        ;;
    source)
        run_source_update
        ;;
    *)
        fail "Unsupported update mode '${MODE}'. Expected 'artifact' or 'source'."
        ;;
esac
