# Sourced by the scripts that call the HCP API.
#
# The token is read from the credentials helper `terraform login` stored it with, sealed to capa's
# TPM, into a variable that is not exported, so the commands a release runs do not inherit it. It
# reaches curl in a header file rather than on its command line, which any process can read in
# /proc. An API token can be given in TF_TOKEN_app_terraform_io instead, as Terraform reads it.

HCP_CREDENTIALS_HELPER="${HCP_CREDENTIALS_HELPER:-$HOME/.terraform.d/plugins/terraform-credentials-tpm}"

read_hcp_token() {
  if [[ -n "${TF_TOKEN_app_terraform_io:-}" ]]; then
    HCP_TOKEN="$TF_TOKEN_app_terraform_io"
  else
    HCP_TOKEN="$("$HCP_CREDENTIALS_HELPER" get app.terraform.io | jq -r '.token // empty')"
  fi
  [[ -n "$HCP_TOKEN" ]] || { echo "error: no HCP token: run terraform login, or set TF_TOKEN_app_terraform_io" >&2; exit 1; }
  export -n HCP_TOKEN
}

# hcp_curl is curl with the token's Authorization header. printf is a builtin, so the token is in no
# process's arguments.
hcp_curl() {
  curl --header @<(printf 'Authorization: Bearer %s\n' "$HCP_TOKEN") "$@"
}
