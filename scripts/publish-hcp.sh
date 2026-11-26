#!/usr/bin/env bash
#
# Publish the artifacts in dist/ (produced by `goreleaser release --clean --skip=publish`)
# to the HCP Terraform private registry.
#
# Requires: curl, jq, and:
#   GPG_KEY_ID  key-id printed by scripts/hcp-register-gpg-key.sh
#
# The HCP token is read from the credentials helper `terraform login` stored it with (see
# scripts/hcp-token.sh), and never enters the environment or a command line.
#
#   GPG_KEY_ID=<key-id> ./scripts/publish-hcp.sh
#
set -euo pipefail

# shellcheck source=scripts/hcp-token.sh
source "$(dirname "${BASH_SOURCE[0]}")/hcp-token.sh"

ORG="${HCP_ORG:-altshift}"
NAMESPACE="${HCP_NAMESPACE:-$ORG}"
NAME="${PROVIDER_NAME:-gws}"
DIST="${DIST_DIR:-dist}"
API="https://app.terraform.io/api/v2"
KEY_ID="${GPG_KEY_ID:-}"

[[ -n "$KEY_ID" ]] || { echo "error: GPG_KEY_ID not set (run scripts/hcp-register-gpg-key.sh)" >&2; exit 1; }
[[ -f "$DIST/metadata.json" ]] || { echo "error: $DIST/metadata.json missing — run goreleaser first" >&2; exit 1; }

VERSION="$(jq -r .version "$DIST/metadata.json")"
PROJECT="$(jq -r .project_name "$DIST/metadata.json")"
SHASUMS="$DIST/${PROJECT}_${VERSION}_SHA256SUMS"
SHASUMS_SIG="${SHASUMS}.sig"

[[ -f "$SHASUMS" ]]     || { echo "error: $SHASUMS missing" >&2; exit 1; }
[[ -f "$SHASUMS_SIG" ]] || { echo "error: $SHASUMS_SIG missing — did the signing step run?" >&2; exit 1; }

# Terraform verifies the checksums against the key the version is published under, so a version
# published under another key than the one that signed them is one no `terraform init` accepts --
# and HCP keeps its number until it is deleted.
sig_key="$(gpg --list-packets "$SHASUMS_SIG" 2>/dev/null | awk '/keyid/ { print toupper($NF); exit }')"
[[ "$sig_key" == "${KEY_ID^^}" ]] || { echo "error: $SHASUMS_SIG is signed by ${sig_key:-no key gpg can read}, not GPG_KEY_ID $KEY_ID" >&2; exit 1; }

read_hcp_token
ct=(--header "Content-Type: application/vnd.api+json")
prov_out="$(mktemp)"
trap 'rm -f "$prov_out"' EXIT

echo ">> Publishing ${NAMESPACE}/${NAME} ${VERSION} to HCP org ${ORG}"

# 1. Ensure the provider exists (422 = already created, which is fine).
prov_payload="$(jq -n --arg name "$NAME" --arg ns "$NAMESPACE" '{
  data: { type: "registry-providers", attributes: {
    name: $name, namespace: $ns, "registry-name": "private" } }
}')"
code="$(hcp_curl -sS -o "$prov_out" -w '%{http_code}' "${ct[@]}" \
  -X POST --data "$prov_payload" "$API/organizations/$ORG/registry-providers")"
case "$code" in
  201) echo "   provider created" ;;
  422) echo "   provider already exists" ;;
  *)   echo "   provider create returned HTTP $code:"; jq . <"$prov_out"; exit 1 ;;
esac

# 2. Create the version; capture the SHA256SUMS upload links.
ver_payload="$(jq -n --arg v "$VERSION" --arg k "$KEY_ID" '{
  data: { type: "registry-provider-versions", attributes: {
    version: $v, "key-id": $k, protocols: ["6.0"] } }
}')"
ver_resp="$(hcp_curl -sS "${ct[@]}" -X POST --data "$ver_payload" \
  "$API/organizations/$ORG/registry-providers/private/$NAMESPACE/$NAME/versions")"
shasums_upload="$(echo "$ver_resp"     | jq -r '.data.links."shasums-upload" // empty')"
shasums_sig_upload="$(echo "$ver_resp" | jq -r '.data.links."shasums-sig-upload" // empty')"
if [[ -z "$shasums_upload" || -z "$shasums_sig_upload" ]]; then
  echo "error: could not create version (already exists?). Response:" >&2
  echo "$ver_resp" | jq . >&2
  exit 1
fi

# 3. Upload the signed checksums. An upload the store refuses fails the run: a version left without
#    them cannot be published again under the same number until it is deleted.
echo ">> Uploading SHA256SUMS + signature"
curl -sS --fail-with-body -X PUT -T "$SHASUMS"     "$shasums_upload"
curl -sS --fail-with-body -X PUT -T "$SHASUMS_SIG" "$shasums_sig_upload"

# 4. Register each platform, then upload its zip.
shopt -s nullglob
for zip in "$DIST/${PROJECT}_${VERSION}"_*.zip; do
  base="$(basename "$zip")"
  rest="${base#"${PROJECT}_${VERSION}_"}"; rest="${rest%.zip}"   # <os>_<arch>
  os="${rest%_*}"; arch="${rest##*_}"
  shasum="$(awk -v f="$base" '$2==f {print $1}' "$SHASUMS")"
  [[ -n "$shasum" ]] || { echo "error: no shasum for $base in SHA256SUMS" >&2; exit 1; }

  echo ">> Platform $os/$arch"
  plat_payload="$(jq -n --arg os "$os" --arg arch "$arch" --arg sha "$shasum" --arg fn "$base" '{
    data: { type: "registry-provider-version-platforms", attributes: {
      os: $os, arch: $arch, shasum: $sha, filename: $fn } }
  }')"
  plat_resp="$(hcp_curl -sS "${ct[@]}" -X POST --data "$plat_payload" \
    "$API/organizations/$ORG/registry-providers/private/$NAMESPACE/$NAME/versions/$VERSION/platforms")"
  bin_upload="$(echo "$plat_resp" | jq -r '.data.links."provider-binary-upload" // empty')"
  if [[ -z "$bin_upload" ]]; then
    echo "error: no upload link for $os/$arch. Response:" >&2
    echo "$plat_resp" | jq . >&2
    exit 1
  fi
  curl -sS --fail-with-body -X PUT -T "$zip" "$bin_upload"
  echo "   uploaded"
done

echo ">> Done. ${NAMESPACE}/${NAME} ${VERSION} is published to the HCP private registry."
