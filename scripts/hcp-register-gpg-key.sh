#!/usr/bin/env bash
#
# One-time: register the provider's signing GPG *public* key with the HCP org.
# Prints the resulting key-id, which you then pass as GPG_KEY_ID to publish-hcp.sh.
#
# Requires: gpg, curl, jq, and an HCP token, read as scripts/hcp-token.sh describes.
#
#   ./scripts/hcp-register-gpg-key.sh
#
set -euo pipefail

# shellcheck source=scripts/hcp-token.sh
source "$(dirname "${BASH_SOURCE[0]}")/hcp-token.sh"

ORG="${HCP_ORG:-altshift}"
# By fingerprint: the keyring also holds the retired key's public half, under the same email.
KEY="${GPG_FINGERPRINT:-ECC40A6D6CA5C7789B933208D06826DF3F80C139}"
read_hcp_token

ascii_armor="$(gpg --armor --export "$KEY")"
[[ -n "$ascii_armor" ]] || { echo "error: no public key found for $KEY" >&2; exit 1; }

payload="$(jq -n --arg ns "$ORG" --arg armor "$ascii_armor" '{
  data: {
    type: "gpg-keys",
    attributes: { namespace: $ns, "ascii-armor": $armor }
  }
}')"

echo ">> Registering GPG key for namespace '$ORG'..."
resp="$(hcp_curl -sS \
  --header "Content-Type: application/vnd.api+json" \
  --request POST \
  --data "$payload" \
  https://app.terraform.io/api/registry/private/v2/gpg-keys)"

echo "$resp" | jq .

key_id="$(echo "$resp" | jq -r '.data.attributes."key-id" // empty')"
[[ -n "$key_id" ]] || { echo "error: HCP registered no key; its response is above" >&2; exit 1; }
echo
echo ">> Registered. key-id = $key_id"
echo ">> Give it to scripts/publish-hcp.sh as GPG_KEY_ID=$key_id"
