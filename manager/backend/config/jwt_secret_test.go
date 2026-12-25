package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestResolveOrCreateJWTSecret_ExplicitSecretSkipsFile(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	explicit := strings.Repeat("a", 32)

	got, err := ResolveOrCreateJWTSecret(configPath, "  "+explicit+"\t")
	if err != nil {
		t.Fatalf("ResolveOrCreateJWTSecret returned error: %v", err)
	}
	if got != explicit {
		t.Fatalf("got %q, want %q", got, explicit)
	}
	if _, err := os.Stat(JWTSecretFilePath(configPath)); !os.IsNotExist(err) {
		t.Fatalf("expected no key file when explicit secret is configured, stat err = %v", err)
	}
}

func TestResolveOrCreateJWTSecret_GenerateAndReuseAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")

	first, err := ResolveOrCreateJWTSecret(configPath, "")
	if err != nil {
		t.Fatalf("first ResolveOrCreateJWTSecret failed: %v", err)
	}
	if len(first) != 64 {
		t.Fatalf("expected 64-char hex secret, got len=%d (%q)", len(first), first)
	}

	keyPath := JWTSecretFilePath(configPath)
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("expected key file %s to exist: %v", keyPath, err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}

	second, err := ResolveOrCreateJWTSecret(configPath, "")
	if err != nil {
		t.Fatalf("second ResolveOrCreateJWTSecret failed: %v", err)
	}
	if second != first {
		t.Fatalf("expected persisted secret %q on restart, got %q", first, second)
	}
}

func TestResolveOrCreateJWTSecret_ConcurrentFirstInitSharesSameSecret(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "manager.json")

	const workers = 8
	results := make([]string, workers)
	errs := make([]error, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			results[idx], errs[idx] = ResolveOrCreateJWTSecret(configPath, "")
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", i, err)
		}
		if len(results[i]) != 64 {
			t.Fatalf("worker %d got invalid secret len=%d", i, len(results[i]))
		}
		if results[i] != results[0] {
			t.Fatalf("worker %d got different secret %q vs %q", i, results[i], results[0])
		}
	}
}

func TestResolveOrCreateJWTSecret_EmptyExistingKeyFileReturnsError(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	keyPath := JWTSecretFilePath(configPath)
	if err := os.WriteFile(keyPath, []byte("   \n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := ResolveOrCreateJWTSecret(configPath, ""); err == nil {
		t.Fatal("expected error when existing jwt_secret.key is empty")
	}
}

func TestResolveOrCreateJWTSecret_UnwritableFallsBackToInMemory(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")

	origWriter := writeJWTSecretFile
	writeJWTSecretFile = func(keyPath, secret string) error {
		return errors.New("read-only file system")
	}
	t.Cleanup(func() { writeJWTSecretFile = origWriter })

	got, err := ResolveOrCreateJWTSecret(configPath, "")
	if err != nil {
		t.Fatalf("expected graceful fallback without error, got: %v", err)
	}
	if got != "" {
		t.Fatalf("expected empty secret to delegate to in-memory fallback, got %q", got)
	}
}
