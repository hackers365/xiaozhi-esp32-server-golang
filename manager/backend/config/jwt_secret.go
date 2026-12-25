package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// DefaultJWTSecretFileName 是在未显式配置 JWT_SECRET / jwt.secret 时，
	// 首次初始化在配置文件同级目录自动生成的独立密钥文件名。
	DefaultJWTSecretFileName = "jwt_secret.key"

	generatedJWTSecretBytes = 32
	concurrentReadRetries   = 5
	concurrentReadDelay     = 10 * time.Millisecond
)

var writeJWTSecretFile = writeSecretFileAtomic

// JWTSecretFilePath 返回配置文件同级目录下的 jwt_secret.key 路径。
func JWTSecretFilePath(configPath string) string {
	dir := "."
	if trimmed := strings.TrimSpace(configPath); trimmed != "" {
		dir = filepath.Dir(trimmed)
	}
	return filepath.Join(dir, DefaultJWTSecretFileName)
}

// ResolveOrCreateJWTSecret 解析或首次初始化生成 JWT 签名密钥（不写入数据库，也不修改原配置文件）。
//
// 优先级：
//  1. 显式配置（JWT_SECRET 环境变量或配置文件 jwt.secret，均已由 LoadWithPath 合并到 configuredSecret）
//  2. 配置文件同级目录下的 jwt_secret.key
//  3. 首次启动原子生成 32 字节（64 位 hex）随机密钥并写入 jwt_secret.key（权限 0600）
//  4. 若目录不可写（例如只读挂载），记录告警并返回空字符串，由 middleware.ConfigureJWT 优雅降级为进程内临时随机密钥
func ResolveOrCreateJWTSecret(configPath, configuredSecret string) (string, error) {
	if secret := strings.TrimSpace(configuredSecret); secret != "" {
		return secret, nil
	}

	keyPath := JWTSecretFilePath(configPath)
	if secret, exists, err := readJWTSecretFile(keyPath); err != nil {
		return "", err
	} else if exists {
		log.Printf("已从密钥文件加载 JWT 密钥: %s", keyPath)
		return secret, nil
	}

	generated, err := generateRandomJWTSecret()
	if err != nil {
		return "", fmt.Errorf("生成随机 JWT 密钥失败: %w", err)
	}

	if err := writeJWTSecretFile(keyPath, generated); err != nil {
		if errors.Is(err, os.ErrExist) {
			secret, readErr := readConcurrentJWTSecretFile(keyPath)
			if readErr != nil {
				return "", readErr
			}
			log.Printf("已从并发创建的密钥文件加载 JWT 密钥: %s", keyPath)
			return secret, nil
		}
		log.Printf("无法写入 JWT 密钥文件 %s (%v)，将降级使用进程内临时随机密钥（重启后需重新登录）", keyPath, err)
		return "", nil
	}

	log.Printf("首次初始化已自动生成并保存 JWT 密钥文件: %s", keyPath)
	return generated, nil
}

func readConcurrentJWTSecretFile(keyPath string) (string, error) {
	var lastErr error
	for i := 0; i < concurrentReadRetries; i++ {
		secret, exists, err := readJWTSecretFile(keyPath)
		if err == nil && exists {
			return secret, nil
		}
		lastErr = err
		time.Sleep(concurrentReadDelay)
	}
	if lastErr != nil {
		return "", lastErr
	}
	return "", fmt.Errorf("并发读取 JWT 密钥文件 %s 失败", keyPath)
}

func readJWTSecretFile(keyPath string) (string, bool, error) {
	raw, err := os.ReadFile(keyPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("读取 JWT 密钥文件 %s 失败: %w", keyPath, err)
	}

	secret := strings.TrimSpace(string(raw))
	if secret == "" {
		return "", false, fmt.Errorf("JWT 密钥文件 %s 为空，请删除后重启以自动生成，或写入至少 32 字节的随机密钥", keyPath)
	}
	return secret, true, nil
}

func generateRandomJWTSecret() (string, error) {
	buf := make([]byte, generatedJWTSecretBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func writeSecretFileAtomic(keyPath, secret string) error {
	dir := filepath.Dir(keyPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	tmpFile, err := os.CreateTemp(dir, ".jwt_secret.*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	defer func() {
		_ = os.Remove(tmpPath)
	}()

	_ = tmpFile.Chmod(0o600)
	if _, err := tmpFile.WriteString(secret + "\n"); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}

	if err := os.Link(tmpPath, keyPath); err == nil {
		return nil
	} else if errors.Is(err, os.ErrExist) {
		return os.ErrExist
	}

	// 部分文件系统（如 FAT32 / 共享目录）不支持硬链接，回退到 O_CREATE|O_EXCL 独占创建
	file, err := os.OpenFile(keyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.WriteString(secret + "\n"); err != nil {
		_ = file.Close()
		_ = os.Remove(keyPath)
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}
