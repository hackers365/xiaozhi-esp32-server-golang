package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestCrossPlatformArchivePreservesExecutableModes(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "package")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"xiaozhi_server", "start.sh", "manager.json"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	archive := filepath.Join(dir, "package.zip")
	if err := zipTree(root, archive); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	for _, file := range z.File {
		if file.Name == "package/xiaozhi_server" || file.Name == "package/start.sh" {
			if file.Mode().Perm() != 0755 {
				t.Errorf("%s mode %o", file.Name, file.Mode().Perm())
			}
		} else if file.Mode().Perm()&0111 != 0 {
			t.Errorf("config is executable: %s", file.Name)
		}
	}
}

func TestRebuildCanReplaceReadOnlyModuleLibraries(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "module.dll"), filepath.Join(dir, "packaged.dll")
	if err := os.WriteFile(src, []byte("module"), 0444); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0444); err != nil {
		t.Fatal(err)
	}
	if err := copyFile(src, dst); err != nil {
		t.Fatal(err)
	}
	if err := copyFile(src, dst); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dst)
	if err != nil || string(data) != "module" {
		t.Fatalf("copy: %q %v", data, err)
	}
}
