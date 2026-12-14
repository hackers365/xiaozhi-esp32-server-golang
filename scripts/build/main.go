// Command build supplies the platform-independent implementation of Make targets.
package main

import (
	"archive/zip"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

func main() {
	action := flag.String("action", "build", "build, release or test")
	cgo := flag.String("cgo", "", "required: 0 or 1")
	platform := flag.String("os", runtime.GOOS, "target OS")
	arch := flag.String("arch", runtime.GOARCH, "target architecture")
	flag.Parse()
	if *cgo != "0" && *cgo != "1" {
		log.Fatal("specify cgo_enable=0 or cgo_enable=1")
	}
	if *action != "build" && *action != "release" && *action != "test" {
		log.Fatal("unknown action")
	}
	if *cgo == "1" {
		target := *platform + "/" + *arch
		switch target {
		case "windows/amd64", "linux/amd64", "darwin/amd64", "darwin/arm64":
		default:
			log.Fatal("bundled native libraries do not support ", target, "; use cgo_enable=0 for this target")
		}
	}
	if *action == "test" {
		env := append(os.Environ(), "CGO_ENABLED="+*cgo)
		run(env, "go", "test", "-mod=readonly", "./scripts/build", "./internal/buildinfo", "./internal/data/client", "./internal/domain/vad", "./internal/domain/asr/aliyun_qwen3", "./internal/domain/asr/aliyun_funasr", "./internal/domain/config/manager", "./internal/util", "./internal/app/server/chat")
		runAt("manager/backend", env, "go", "test", "./controllers", "./services/runtimecapabilities")
		return
	}
	version := os.Getenv("VERSION")
	if version == "" {
		if out, err := exec.Command("git", "describe", "--always", "--dirty").Output(); err == nil {
			version = strings.TrimSpace(string(out))
		} else {
			version = "dev"
		}
	}
	if !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`).MatchString(version) {
		log.Fatal("VERSION must contain only letters, digits, dots, underscores, plus signs and hyphens")
	}
	// Frontend compilation runs on the host before embedding its output.
	npm := "npm"
	if runtime.GOOS == "windows" {
		npm = "npm.cmd"
	}
	if os.Getenv("PREBUILT_UI") != "1" {
		runAt("manager/frontend", nil, npm, "ci", "--no-audit", "--no-fund")
		runAt("manager/frontend", nil, npm, "run", "build")
	}
	if _, err := os.Stat("manager/frontend/dist/index.html"); err != nil {
		log.Fatal("frontend dist/index.html is required: ", err)
	}
	// This directory is generated and must match the current Vite manifest.
	uiTarget, err := filepath.Abs("manager/backend/static/dist")
	if err != nil {
		log.Fatal(err)
	}
	workspace, err := os.Getwd()
	if err != nil {
		log.Fatal(err)
	}
	if !strings.HasPrefix(uiTarget, workspace+string(filepath.Separator)) {
		log.Fatal("frontend target must be inside the workspace")
	}
	if err = os.RemoveAll(uiTarget); err != nil {
		log.Fatal(err)
	}
	if err := copyTree("manager/frontend/dist", "manager/backend/static/dist"); err != nil {
		log.Fatal(err)
	}
	targets := [][2]string{{*platform, *arch}}
	if *action == "release" && *cgo == "0" {
		targets = [][2]string{{"windows", "amd64"}, {"windows", "arm64"}, {"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "amd64"}, {"darwin", "arm64"}}
	}
	for _, target := range targets {
		build(target[0], target[1], *cgo, version)
	}
}

func packageName(platform, arch, version, cgo string) string {
	if platform == "darwin" {
		platform = "macos"
	}
	name := "xiaozhi_server-" + platform + "-" + arch + "-" + version
	if cgo == "0" {
		name += "-lite"
	}
	return name
}

func build(platform, arch, cgo, version string) {
	tags := "manager embed_ui"
	if cgo == "1" {
		tags += " asr_server"
	}
	name := packageName(platform, arch, version, cgo)
	dir := filepath.Join("dist", platform+"-"+arch, name)
	workspace, err := os.Getwd()
	if err != nil {
		log.Fatal(err)
	}
	if err := prepareCleanDir(workspace, dir); err != nil {
		log.Fatal(err)
	}
	bin := "xiaozhi_server"
	if platform == "windows" {
		bin += ".exe"
	}
	env := append(os.Environ(), "CGO_ENABLED="+cgo, "GOOS="+platform, "GOARCH="+arch)
	run(env, "go", "build", "-mod=readonly", "-trimpath", "-tags", tags, "-ldflags", "-s -w -X xiaozhi-esp32-server-golang/internal/buildinfo.Version="+version, "-o", filepath.Join(dir, bin), "./cmd/server")
	metadata, err := json.MarshalIndent(map[string]interface{}{"version": version, "os": platform, "arch": arch, "cgo_enabled": cgo == "1"}, "", "  ")
	if err != nil {
		log.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "build-info.json"), metadata, 0644); err != nil {
		log.Fatal(err)
	}
	for _, file := range []string{"main_config.yaml", "manager.json"} {
		if err := copyFile(filepath.Join("build/common", file), filepath.Join(dir, file)); err != nil {
			log.Fatal(err)
		}
	}
	for _, folder := range []string{"data"} {
		if err := copyTree(filepath.Join("build/common", folder), filepath.Join(dir, folder)); err != nil {
			log.Fatal(err)
		}
	}
	if cgo == "1" {
		for _, folder := range []string{"models"} {
			if err := copyTree(filepath.Join("build/common", folder), filepath.Join(dir, folder)); err != nil {
				log.Fatal(err)
			}
		}
		if err := copyFile("build/common/asr_server.json", filepath.Join(dir, "asr_server.json")); err != nil {
			log.Fatal(err)
		}
		// Keep each backend's expected relative library layout in the package.
		nativePath := map[string]string{"windows": "Windows/x64", "linux": "Linux/x64", "darwin": "macOS"}[platform]
		if nativePath == "" {
			log.Fatal("unsupported native platform: ", platform)
		}
		if err := copyTree(filepath.Join("lib/ten-vad/lib", nativePath), filepath.Join(dir, "ten-vad/lib", nativePath)); err != nil {
			log.Fatal(err)
		}
		if err := copyNativeLibraries(env, tags, platform, dir); err != nil {
			log.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "start.sh"), []byte("#!/bin/sh\ncd -- \"$(dirname -- \"$0\")\"\nexport LD_LIBRARY_PATH=\"$PWD:$PWD/ten-vad/lib/Linux/x64${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}\"\nexport DYLD_LIBRARY_PATH=\"$PWD${DYLD_LIBRARY_PATH:+:$DYLD_LIBRARY_PATH}\"\nexport DYLD_FRAMEWORK_PATH=\"$PWD/ten-vad/lib/macOS${DYLD_FRAMEWORK_PATH:+:$DYLD_FRAMEWORK_PATH}\"\nexec ./xiaozhi_server \"$@\"\n"), 0755); err != nil {
		log.Fatal(err)
	}
	if platform == "windows" {
		if err := os.WriteFile(filepath.Join(dir, "start.bat"), []byte("@echo off\r\ncd /d \"%~dp0\"\r\nxiaozhi_server.exe %*\r\n"), 0644); err != nil {
			log.Fatal(err)
		}
	}
	if err := zipTree(dir, filepath.Join("dist", name+".zip")); err != nil {
		log.Fatal(err)
	}
	fmt.Println(dir)
}

// Copy libraries from the selected native backend and explicitly configured
// linker directories. The deployment still needs the platform's system runtime.
func copyNativeLibraries(env []string, tags, platform, dst string) error {
	cmd := exec.Command("go", "list", "-mod=readonly", "-deps", "-tags", tags, "-f", `{{if .CgoFiles}}{{.Dir}}|{{join .CgoLDFLAGS ";"}}{{end}}`, "./cmd/server")
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("locate native libraries: %w", err)
	}
	dirs := []string{}
	for _, line := range strings.Split(string(out), "\n") {
		parts := strings.Split(strings.TrimSpace(line), "|")
		if len(parts) != 2 {
			continue
		}
		flags := strings.Split(parts[1], ";")
		for i, f := range flags {
			if f == "-L" && i+1 < len(flags) {
				dirs = append(dirs, flags[i+1])
			} else if strings.HasPrefix(f, "-L") {
				dirs = append(dirs, strings.TrimPrefix(f, "-L"))
			}
		}
	}
	for _, key := range []string{"LIBRARY_PATH", "PATH"} {
		dirs = append(dirs, filepath.SplitList(os.Getenv(key))...)
	}
	for _, f := range strings.Fields(os.Getenv("CGO_LDFLAGS")) {
		if strings.HasPrefix(f, "-L") {
			dirs = append(dirs, strings.TrimPrefix(f, "-L"))
		}
	}
	if base := os.Getenv("ONNXRUNTIME_DIR"); base != "" {
		dirs = append(dirs, filepath.Join(base, "lib"))
	}
	seen := map[string]bool{}
	copied := map[string]bool{}
	for _, dir := range dirs {
		dir = filepath.Clean(dir)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			backend := strings.Contains(name, "onnxruntime") || strings.Contains(name, "sherpa-onnx") || strings.Contains(name, "ten_vad")
			dynamic := isDynamicLibrary(platform, name)
			if backend && dynamic && !entry.IsDir() && !copied[name] {
				copied[name] = true
				if err = copyFile(filepath.Join(dir, name), filepath.Join(dst, name)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

var linuxSharedLibPattern = regexp.MustCompile(`\.so(\.[0-9]+)*$`)

func isDynamicLibrary(platform, name string) bool {
	lower := strings.ToLower(name)
	switch platform {
	case "windows":
		return strings.HasSuffix(lower, ".dll")
	case "linux":
		return linuxSharedLibPattern.MatchString(name)
	case "darwin":
		return strings.HasSuffix(lower, ".dylib")
	default:
		return false
	}
}

func prepareCleanDir(root, dir string) error {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(absDir, absRoot+string(filepath.Separator)) {
		return fmt.Errorf("target directory must be inside %s", absRoot)
	}
	if err := os.RemoveAll(absDir); err != nil {
		return err
	}
	return os.MkdirAll(absDir, 0755)
}

func run(env []string, name string, args ...string) { runAt("", env, name, args...) }
func runAt(dir string, env []string, name string, args ...string) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	if err := cmd.Run(); err != nil {
		log.Fatalf("%s %s: %v", name, strings.Join(args, " "), err)
	}
}
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err = os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	info, err := in.Stat()
	if err != nil {
		return err
	}
	// Go's module cache is read-only. Generated packages must remain writable
	// so a later build can replace bundled libraries on Windows as well.
	mode := info.Mode().Perm() | 0600
	if err = os.Chmod(dst, mode); err != nil && !os.IsNotExist(err) {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0755)
		}
		return copyFile(path, filepath.Join(dst, rel))
	})
}
func zipTree(src, dst string) error {
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	z := zip.NewWriter(f)
	err = filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(filepath.Dir(src), path)
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(rel)
		header.Method = zip.Deflate
		// Windows cannot represent Unix executable bits on the generated files.
		if info.Name() == "xiaozhi_server" || strings.HasSuffix(info.Name(), ".sh") {
			header.SetMode(0755)
		}
		w, err := z.CreateHeader(header)
		if err != nil {
			return err
		}
		r, err := os.Open(path)
		if err != nil {
			return err
		}
		defer r.Close()
		_, err = io.Copy(w, r)
		return err
	})
	closeErr := z.Close()
	if err != nil {
		return err
	}
	return closeErr
}
