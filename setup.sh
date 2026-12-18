#!/usr/bin/env bash
set -euo pipefail

# Raah-Daro (راه درو) Verified HTTPS Bootstrap Installer
# Enforces HTTPS transport, SHA-256 digest verification, and Ed25519 signature
# verification via `raah-daro update verify` (internal/update) before running install.sh.
# Fails closed on any missing trust root or verification error.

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
            RAAH_DARO_RELEASE_URL|RAAH_DARO_VERSION|RAAH_DARO_SIGNING_PUBKEY|RAAH_DARO_SIGNER_FINGERPRINT|RAAH_DARO_EXPECTED_SHA256|RAAH_DARO_VERIFIER_BIN)
                if [ -z "${!key:-}" ]; then
                    printf -v "$key" '%s' "$val"
                fi
                ;;
        esac
    done < "$cfg"
}

load_update_config "$CONFIG_FILE"

RELEASE_URL="${RAAH_DARO_RELEASE_URL:-}"
VERSION="${RAAH_DARO_VERSION:-}"
SIGNING_PUBKEY="${RAAH_DARO_SIGNING_PUBKEY:-/etc/raah-daro/release-signing.pub}"
SIGNER_FINGERPRINT="${RAAH_DARO_SIGNER_FINGERPRINT:-}"
EXPECTED_SHA256="${RAAH_DARO_EXPECTED_SHA256:-}"
VERIFIER_BIN="${RAAH_DARO_VERIFIER_BIN:-}"

usage() {
    cat <<'EOF'
Raah-Daro Verified HTTPS Bootstrap Installer

Required configuration (via environment variables or /etc/raah-daro/update.env):
  RAAH_DARO_RELEASE_URL         HTTPS base URL hosting signed release tarballs (must start with https://)
  RAAH_DARO_VERSION             Release version tag to install (e.g. v0.8.1)
  RAAH_DARO_SIGNING_PUBKEY      Local path to trusted Ed25519 release public key PEM
                                (default: /etc/raah-daro/release-signing.pub)

Trust bootstrap requirement (one of the following is required):
  - An existing trusted binary at /usr/local/bin/raah-daro (or RAAH_DARO_VERIFIER_BIN), OR
  - RAAH_DARO_EXPECTED_SHA256   Out-of-band pinned SHA-256 hex digest of the release tarball

Optional:
  RAAH_DARO_SIGNER_FINGERPRINT  Pinned 64-hex Ed25519 SPKI SHA-256 signer fingerprint
  RAAH_DARO_UPDATE_CONF         Alternate config file path (default: /etc/raah-daro/update.env)

Additional arguments are forwarded to install.sh after verification passes.
EOF
}

if [ "${1:-}" = "-h" ] || [ "${1:-}" = "--help" ]; then
    usage
    exit 0
fi

fail() {
    echo "Error: $*" >&2
    exit 1
}

if [ -z "${RELEASE_URL}" ]; then
    fail "RAAH_DARO_RELEASE_URL is not set. Configure an https:// release base URL via environment or ${CONFIG_FILE}."
fi
case "${RELEASE_URL}" in
    https://*)
        RELEASE_URL="${RELEASE_URL%/}"
        ;;
    *)
        fail "Refusing insecure release URL '${RELEASE_URL}'. Only https:// URLs are permitted."
        ;;
esac

if [ -z "${VERSION}" ]; then
    fail "RAAH_DARO_VERSION is not set. Specify the target release version (e.g. RAAH_DARO_VERSION=v0.8.1)."
fi
if [[ ! "${VERSION}" =~ ^[A-Za-z0-9._-]+$ ]]; then
    fail "Invalid RAAH_DARO_VERSION '${VERSION}'."
fi

if [ ! -r "${SIGNING_PUBKEY}" ]; then
    fail "Trusted Ed25519 signing public key not found or unreadable at '${SIGNING_PUBKEY}'. Provision the public key out-of-band before running setup.sh."
fi

if [ -n "${EXPECTED_SHA256}" ]; then
    EXPECTED_SHA256="$(printf '%s' "${EXPECTED_SHA256}" | tr '[:upper:]' '[:lower:]')"
    if [[ ! "${EXPECTED_SHA256}" =~ ^[0-9a-f]{64}$ ]]; then
        fail "Invalid RAAH_DARO_EXPECTED_SHA256: must be a 64-character hex SHA-256 digest."
    fi
fi

if ! command -v sha256sum >/dev/null 2>&1; then
    fail "sha256sum is required to verify downloaded artifacts."
fi

ARCH="$(uname -m)"
case "${ARCH}" in
    x86_64|amd64)
        PKG_ARCH="amd64"
        ;;
    aarch64|arm64)
        PKG_ARCH="arm64"
        ;;
    *)
        fail "Unsupported architecture: ${ARCH}"
        ;;
esac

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

TARBALL="raah-daro-${VERSION}-linux-${PKG_ARCH}.tar.gz"
SHA_FILE="${TARBALL}.sha256"
MANIFEST_URL="${RELEASE_URL}/raah-daro-${VERSION}-linux-${PKG_ARCH}.manifest.json"

TEMP_DIR="$(mktemp -d /tmp/raah-daro-install.XXXXXX)"
cleanup() {
    rm -rf "${TEMP_DIR}"
}
trap cleanup EXIT INT TERM

echo "• Downloading Raah-Daro ${VERSION} (${PKG_ARCH}) over HTTPS from ${RELEASE_URL}..."
download_https "${RELEASE_URL}/${TARBALL}" "${TEMP_DIR}/${TARBALL}" \
    || fail "Failed to download release archive from ${RELEASE_URL}/${TARBALL}."
download_https "${RELEASE_URL}/${SHA_FILE}" "${TEMP_DIR}/${SHA_FILE}" \
    || fail "Failed to download SHA-256 checksum file from ${RELEASE_URL}/${SHA_FILE}. Refusing unverified install."

echo "• Verifying archive SHA-256 checksum..."
ACTUAL_SHA256="$(sha256sum "${TEMP_DIR}/${TARBALL}" | awk '{print tolower($1)}')"
MANIFEST_SHA256="$(awk -v target="${TARBALL}" '($2 == target || $2 == ("*" target)) { print tolower($1); exit }' "${TEMP_DIR}/${SHA_FILE}")"
if [[ ! "${MANIFEST_SHA256}" =~ ^[0-9a-f]{64}$ ]]; then
    fail "Checksum file ${SHA_FILE} does not contain a valid SHA-256 entry for ${TARBALL}."
fi
if [ "${ACTUAL_SHA256}" != "${MANIFEST_SHA256}" ]; then
    fail "SHA-256 mismatch for ${TARBALL} (got ${ACTUAL_SHA256}, expected ${MANIFEST_SHA256}). Aborting without installing."
fi
if [ -n "${EXPECTED_SHA256}" ] && [ "${ACTUAL_SHA256}" != "${EXPECTED_SHA256}" ]; then
    fail "Pinned RAAH_DARO_EXPECTED_SHA256 mismatch for ${TARBALL} (got ${ACTUAL_SHA256}, pinned ${EXPECTED_SHA256}). Aborting without installing."
fi

EXTRACT_DIR="${TEMP_DIR}/extract"
mkdir -p "${EXTRACT_DIR}"
echo "• Extracting archive into isolated staging directory..."
tar -xzf "${TEMP_DIR}/${TARBALL}" -C "${EXTRACT_DIR}"

# Locate binary and signed release manifest inside archive (supports both offline bundle and flat layouts)
EXTRACTED_BIN=""
MANIFEST_FILE=""
INSTALLER_SCRIPT=""
if [ -f "${EXTRACT_DIR}/raah-daro" ]; then
    EXTRACTED_BIN="${EXTRACT_DIR}/raah-daro"
else
    EXTRACTED_BIN="$(find "${EXTRACT_DIR}" -maxdepth 3 -type f -path '*/bin/raah-daro' | head -n 1 || true)"
fi
[ -n "${EXTRACTED_BIN}" ] && [ -f "${EXTRACTED_BIN}" ] \
    || fail "Archive ${TARBALL} does not contain a raah-daro binary. Aborting."
chmod 0755 "${EXTRACTED_BIN}"

for cand in \
    "${EXTRACT_DIR}/release-manifest.json" \
    "${EXTRACT_DIR}/raah-daro.manifest.json" \
    "$(find "${EXTRACT_DIR}" -maxdepth 2 -type f -name 'release-manifest.json' | head -n 1 || true)"; do
    if [ -n "${cand}" ] && [ -f "${cand}" ]; then
        MANIFEST_FILE="${cand}"
        break
    fi
done
if [ -z "${MANIFEST_FILE}" ]; then
    MANIFEST_FILE="${TEMP_DIR}/release-manifest.json"
    download_https "${MANIFEST_URL}" "${MANIFEST_FILE}" \
        || fail "Signed release manifest not found inside archive or at ${MANIFEST_URL}. Refusing unverified install."
fi

# Select a trusted verifier binary (never execute an unverified downloaded binary to verify itself)
TRUSTED_VERIFIER=""
if [ -n "${VERIFIER_BIN}" ]; then
    [ -x "${VERIFIER_BIN}" ] || fail "RAAH_DARO_VERIFIER_BIN '${VERIFIER_BIN}' is not executable."
    TRUSTED_VERIFIER="${VERIFIER_BIN}"
elif [ -x "/usr/local/bin/raah-daro" ]; then
    TRUSTED_VERIFIER="/usr/local/bin/raah-daro"
elif [ -n "${EXPECTED_SHA256}" ]; then
    # Archive integrity was already pinned out-of-band by RAAH_DARO_EXPECTED_SHA256.
    TRUSTED_VERIFIER="${EXTRACTED_BIN}"
else
    fail "Cannot bootstrap trust: no existing /usr/local/bin/raah-daro (or RAAH_DARO_VERIFIER_BIN) and no out-of-band RAAH_DARO_EXPECTED_SHA256 provided. Refusing to execute unverified binary."
fi

echo "• Verifying Ed25519 release signature via internal/update (${TRUSTED_VERIFIER})..."
VERIFY_ARGS=(
    update verify
    --bin "${EXTRACTED_BIN}"
    --manifest "${MANIFEST_FILE}"
    --pub "${SIGNING_PUBKEY}"
)
if [ -n "${SIGNER_FINGERPRINT}" ]; then
    VERIFY_ARGS+=(--fingerprint "${SIGNER_FINGERPRINT}")
fi
if ! "${TRUSTED_VERIFIER}" "${VERIFY_ARGS[@]}"; then
    fail "Ed25519 release signature verification failed for ${TARBALL}. Aborting without installing."
fi

if [ -f "${EXTRACT_DIR}/install.sh" ]; then
    INSTALLER_SCRIPT="${EXTRACT_DIR}/install.sh"
else
    INSTALLER_SCRIPT="$(find "${EXTRACT_DIR}" -maxdepth 2 -type f \( -name 'install.sh' -o -name 'install-offline.sh' \) | head -n 1 || true)"
fi
[ -n "${INSTALLER_SCRIPT}" ] && [ -f "${INSTALLER_SCRIPT}" ] \
    || fail "Verified archive does not contain install.sh or install-offline.sh."
chmod 0755 "${INSTALLER_SCRIPT}"

echo "• Verification passed. Launching installer..."
cd "$(dirname "${INSTALLER_SCRIPT}")"

if [ "$(basename "${INSTALLER_SCRIPT}")" = "install-offline.sh" ]; then
    if [ "$#" -gt 0 ]; then
        ./install-offline.sh "$@"
    else
        ./install-offline.sh
    fi
elif [ "$#" -gt 0 ]; then
    ./install.sh --bin "${EXTRACTED_BIN}" "$@"
elif [ -t 0 ]; then
    ./install.sh --bin "${EXTRACTED_BIN}"
elif [ -t 1 ] && [ -r /dev/tty ] && [ -w /dev/tty ]; then
    ./install.sh --bin "${EXTRACTED_BIN}" </dev/tty
else
    ./install.sh --bin "${EXTRACTED_BIN}"
fi
