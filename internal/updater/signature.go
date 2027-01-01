package updater

import (
	"bytes"
	"crypto/ed25519"
	_ "embed"
	"encoding/base64"
	"fmt"
	"strings"
)

// release.pub holds the public half of the key that signs SHA256SUMS
// (base64; lines starting with # are comments). scripts/update-signing-key.sh
// writes it. With a key in it, a release without a valid signature is
// refused; without one, the checksums only protect against broken downloads.
//
//go:embed release.pub
var releasePub string

func releaseKey() []byte { return parseKey(releasePub) }

// parseKey returns the key in text (nil = none). A damaged key makes every
// signature check fail instead of turning the check off.
func parseKey(text string) []byte {
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, err := base64.StdEncoding.DecodeString(line)
		if err != nil || len(key) != ed25519.PublicKeySize {
			return []byte{}
		}
		return key
	}
	return nil
}

// verify checks the signature (base64) of rel's checksums. Its channel and
// version are signed too: nobody can offer an old release again as a new one.
// scripts/sign-checksums.sh signs the same text.
func verify(key []byte, rel Release, sums, signature []byte) error {
	sig, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(signature)))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSignature, err)
	}
	text := append(fmt.Appendf(nil, "whats4linux %s %s\n", rel.Channel, rel.Version), sums...)
	if len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, text, sig) {
		return ErrSignature
	}
	return nil
}
