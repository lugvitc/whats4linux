#!/usr/bin/env bash
# update-signing-key.sh PRIVATE_KEY_FILE
#
# Run this once, as an admin of the repository, to have releases signed:
#   1. makes an Ed25519 key in PRIVATE_KEY_FILE (an existing one is kept),
#   2. makes the GitHub environment "release", which only workflows on master
#      may use, and stores the key there as the secret UPDATE_SIGNING_KEY,
#   3. writes the public half to internal/updater/release.pub: commit that.
#
# Keep PRIVATE_KEY_FILE somewhere safe and outside the repository. GitHub never
# shows a secret again, and every installed version with this public key refuses
# updates that another key signed.
set -euo pipefail

if [[ $# -ne 1 ]]; then
  echo "usage: $0 PRIVATE_KEY_FILE" >&2
  exit 2
fi
repo=lugvitc/whats4linux
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
mkdir -p "$(dirname "$1")"
file=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
if [[ $file == "$root"/* ]]; then
  echo "$file is inside the repository." >&2
  exit 1
fi
if [[ ! -e $file ]]; then
  (umask 077 && openssl genpkey -algorithm ed25519 -out "$file")
fi
public=$(openssl pkey -in "$file" -pubout -outform DER | tail -c 32 | base64 -w 0)

gh api --method PUT "repos/$repo/environments/release" --silent --input - \
  <<< '{"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}'
policies="repos/$repo/environments/release/deployment-branch-policies"
if ! gh api "$policies" --jq '.branch_policies[].name' | grep -Fxq master; then
  gh api --method POST "$policies" --silent -f name=master -f type=branch
fi
gh secret set UPDATE_SIGNING_KEY --repo "$repo" --env release < "$file"

cat > "$root/internal/updater/release.pub" <<EOF
# Public half of the key that signs the releases (Ed25519, base64).
# scripts/update-signing-key.sh wrote it.
$public
EOF
echo "Commit internal/updater/release.pub and keep $file safe."
