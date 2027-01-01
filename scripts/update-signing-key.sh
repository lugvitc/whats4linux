#!/usr/bin/env bash
# update-signing-key.sh PRIVATE_KEY_FILE
#
# Run this once, as a maintainer, to have releases signed:
#   1. makes an Ed25519 key in PRIVATE_KEY_FILE (an existing one is kept),
#   2. stores it as the repository secret UPDATE_SIGNING_KEY,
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
gh secret set UPDATE_SIGNING_KEY --repo lugvitc/whats4linux < "$file"
cat > "$root/internal/updater/release.pub" <<EOF
# Public half of the key that signs SHA256SUMS (Ed25519, base64).
# scripts/update-signing-key.sh wrote it.
$public
EOF
echo "Commit internal/updater/release.pub and keep $file safe."
