package updater

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The scripts that make the key and sign a release fit to what the app checks.
func TestSigningScripts(t *testing.T) {
	for _, tool := range []string{"openssl", "bash"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(err)
		}
	}
	// A copy of the repository's layout, and a gh that keeps the secret here.
	dir := t.TempDir()
	repo, bin := filepath.Join(dir, "repo"), filepath.Join(dir, "bin")
	secret, calls := filepath.Join(dir, "secret"), filepath.Join(dir, "calls")
	for _, d := range []string{filepath.Join(repo, "scripts"), filepath.Join(repo, "internal", "updater"), bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"sign-checksums.sh", "update-signing-key.sh"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "scripts", name))
		if err != nil {
			t.Skip(err) // tests run without the scripts (packages)
		}
		if err := os.WriteFile(filepath.Join(repo, "scripts", name), raw, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\necho \"$*\" >>\""+calls+"\"\n[ \"$1\" != secret ] || cat >\""+secret+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	run := func(env, script string, args ...string) error {
		cmd := exec.Command("bash", append([]string{filepath.Join(repo, "scripts", script)}, args...)...)
		cmd.Env = append(os.Environ(), "UPDATE_SIGNING_KEY="+env)
		out, err := cmd.CombinedOutput()
		t.Logf("%s: %s", script, out)
		return err
	}
	pub, sums := filepath.Join(repo, "internal", "updater", "release.pub"), filepath.Join(dir, "SHA256SUMS")
	if err := errors.Join(os.WriteFile(pub, []byte("# no key\n"), 0o644), os.WriteFile(sums, []byte("abc  file\n"), 0o644)); err != nil {
		t.Fatal(err)
	}
	if err := run("", "sign-checksums.sh", pub, "nightly", "1.2", sums); err != nil {
		t.Errorf("without a key: %v", err)
	}
	if _, err := os.Stat(sums + ".sig"); err == nil {
		t.Error("signed without a key")
	}

	if err := run("", "update-signing-key.sh", filepath.Join(repo, "key.pem")); err == nil {
		t.Error("put the private key into the repository")
	}
	private := filepath.Join(dir, "safe place", "key.pem")
	if err := run("", "update-signing-key.sh", private); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(private); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("private key: %v %v", fi, err)
	}
	text, _ := os.ReadFile(pub)
	key := parseKey(string(text))
	if len(key) != 32 {
		t.Fatalf("release.pub: %s", text)
	}
	pem, err := os.ReadFile(secret)
	if err != nil {
		t.Fatal(err)
	}
	// Only workflows on master may read the key.
	asked, _ := os.ReadFile(calls)
	for _, want := range []string{"environments/release --silent", "-f name=master -f type=branch", "secret set UPDATE_SIGNING_KEY --repo lugvitc/whats4linux --env release"} {
		if !strings.Contains(string(asked), want) {
			t.Errorf("gh was not asked for %q: %s", want, asked)
		}
	}
	if err := run("", "sign-checksums.sh", pub, "nightly", "1.2", sums); err == nil {
		t.Error("a release stays unsigned although the app wants a signature")
	}
	if err := run(strings.TrimSpace(string(pem)), "sign-checksums.sh", pub, "nightly", "1.2", sums); err != nil {
		t.Fatal(err)
	}
	sig, err := os.ReadFile(sums + ".sig")
	if err != nil {
		t.Fatal(err)
	}
	rel := Release{Channel: Nightly, Version: "1.2"}
	if err := verify(key, rel, []byte("abc  file\n"), sig); err != nil {
		t.Errorf("the app refuses the signature: %v", err)
	}
	if err := verify(key, rel, []byte("abd  file\n"), sig); !errors.Is(err, ErrSignature) {
		t.Errorf("other checksums: %v", err)
	}
	for _, other := range []Release{{Channel: Nightly, Version: "1.3"}, {Channel: Stable, Version: "1.2"}} {
		if err := verify(key, other, []byte("abc  file\n"), sig); !errors.Is(err, ErrSignature) {
			t.Errorf("offered as %s %s: %v", other.Channel, other.Version, err)
		}
	}

	// Another private key than the published one.
	other := filepath.Join(dir, "other.pem")
	if out, err := exec.Command("openssl", "genpkey", "-algorithm", "ed25519", "-out", other).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	wrong, _ := os.ReadFile(other)
	if err := run(string(wrong), "sign-checksums.sh", pub, "nightly", "1.2", sums); err == nil {
		t.Error("signed with a key the app does not know")
	}
}
