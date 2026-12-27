//go:build linux

package updater

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCopyAndReplaceFileLinux(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.AppImage")
	bak := filepath.Join(dir, "dst.AppImage.bak")
	dst := filepath.Join(dir, "dst.AppImage")

	oldContent := []byte("#!/bin/sh\necho old\n")
	newContent := []byte("#!/bin/sh\necho new\n")
	if err := os.WriteFile(dst, oldContent, 0o644); err != nil {
		t.Fatalf("write dst: %v", err)
	}
	if err := copyFile(dst, bak); err != nil {
		t.Fatalf("copyFile: %v", err)
	}
	if got, err := os.ReadFile(bak); err != nil || string(got) != string(oldContent) {
		t.Fatalf("backup mismatch: got=%q err=%v", got, err)
	}
	if info, err := os.Stat(bak); err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("expected executable backup, mode=%v err=%v", info.Mode(), err)
	}

	if err := os.WriteFile(src, newContent, 0o644); err != nil {
		t.Fatalf("write src: %v", err)
	}
	if err := replaceFile(src, dst); err != nil {
		t.Fatalf("replaceFile: %v", err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != string(newContent) {
		t.Fatalf("replaced dst mismatch: got=%q err=%v", got, err)
	}
	if info, err := os.Stat(dst); err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("expected executable replaced file, mode=%v err=%v", info.Mode(), err)
	}
}

func TestApplyLinuxAppImageBackupAndReplace(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "Whats4Linux.AppImage")
	downloaded := filepath.Join(dir, "downloaded.AppImage")
	oldContent := []byte("#!/bin/sh\necho old\n")
	newContent := []byte(fmt.Sprintf("#!/bin/sh\nexit 0\n"))

	if err := os.WriteFile(target, oldContent, 0o755); err != nil {
		t.Fatalf("write target: %v", err)
	}
	if err := os.WriteFile(downloaded, newContent, 0o644); err != nil {
		t.Fatalf("write downloaded: %v", err)
	}

	t.Setenv("APPIMAGE", target)
	shouldQuit, err := Apply(downloaded)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !shouldQuit {
		t.Fatal("expected shouldQuit=true for $APPIMAGE self-update")
	}

	// Verify backup holds the old binary and target holds the new executable.
	bak := target + ".bak"
	if got, err := os.ReadFile(bak); err != nil || string(got) != string(oldContent) {
		t.Fatalf("backup mismatch: got=%q err=%v", got, err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != string(newContent) {
		t.Fatalf("target mismatch: got=%q err=%v", got, err)
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("expected executable target, mode=%v err=%v", info.Mode(), err)
	}
	// Give the spawned waiter briefly to start cleanly.
	time.Sleep(50 * time.Millisecond)
}

func TestApplyLinuxMissingTargetErrors(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.AppImage")
	downloaded := filepath.Join(dir, "downloaded.AppImage")
	if err := os.WriteFile(downloaded, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatalf("write downloaded: %v", err)
	}
	t.Setenv("APPIMAGE", missing)
	shouldQuit, err := Apply(downloaded)
	if err == nil {
		t.Fatal("expected error when $APPIMAGE target does not exist")
	}
	if shouldQuit {
		t.Fatal("expected shouldQuit=false on backup error")
	}
}
