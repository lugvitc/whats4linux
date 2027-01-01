#!/usr/bin/env bash
# sign-checksums.sh PUBLIC_KEY_FILE SHA256SUMS
#
# Writes SHA256SUMS.sig with the private key in $UPDATE_SIGNING_KEY (PEM). Does
# nothing while PUBLIC_KEY_FILE (internal/updater/release.pub) has no key. With
# one, the app refuses unsigned releases, so a missing or wrong private key is
# an error here.
set -euo pipefail

key=$(grep -v -e '^#' -e '^[[:space:]]*$' "$1" | head -n 1 || true)
sums=$2
if [[ -z $key ]]; then
  echo "No key in $1: $sums stays unsigned."
  exit 0
fi
if [[ -z ${UPDATE_SIGNING_KEY:-} ]]; then
  echo "$1 has a key, but UPDATE_SIGNING_KEY is not set." >&2
  exit 1
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
(umask 077 && printf '%s\n' "$UPDATE_SIGNING_KEY" > "$work/key.pem")
openssl pkeyutl -sign -rawin -inkey "$work/key.pem" -in "$sums" -out "$work/sig"
# The public key as OpenSSL reads it: a fixed header and the 32 bytes.
{ printf '\x30\x2a\x30\x05\x06\x03\x2b\x65\x70\x03\x21\x00'; base64 -d <<< "$key"; } > "$work/pub.der"
openssl pkeyutl -verify -rawin -pubin -keyform DER -inkey "$work/pub.der" -in "$sums" -sigfile "$work/sig"
base64 -w 0 "$work/sig" > "$sums.sig"
echo >> "$sums.sig"
echo "Signed $sums."
