// secret_at_rest.go: 落盘密钥封装、解密与密钥派生。
package core

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// secretEncPrefix 标记已加密的连接密钥；无前缀的值按历史明文处理并在读取后原样可用。
const secretEncPrefix = "enc:v1:"

const relayKeyFile = ".relay_secret_key"

var (
	relayKeyOnce sync.Once
	relayKey     []byte
	relayKeyErr  error
)

// relaySecretKey 返回本地加密密钥：优先取环境变量 JIYING_SECRET_KEY，
// 否则使用数据目录下 0600 的密钥文件，首次使用时生成。
func relaySecretKey() ([]byte, error) {
	relayKeyOnce.Do(func() {
		if v := strings.TrimSpace(os.Getenv("JIYING_SECRET_KEY")); v != "" {
			if raw, err := decodeKey(v); err == nil {
				relayKey = raw
				return
			}
			relayKeyErr = errKeyFormat
			return
		}
		path := filepath.Join(DataHome, relayKeyFile)
		if raw, err := os.ReadFile(path); err == nil {
			if key, err := decodeKey(strings.TrimSpace(string(raw))); err == nil {
				relayKey = key
				return
			}
		}
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			relayKeyErr = err
			return
		}
		if err := os.MkdirAll(DataHome, 0o700); err != nil {
			relayKeyErr = err
			return
		}
		if err := os.WriteFile(path, []byte(hex.EncodeToString(key)+"\n"), 0o600); err != nil {
			relayKeyErr = err
			return
		}
		relayKey = key
	})
	return relayKey, relayKeyErr
}

func decodeKey(s string) ([]byte, error) {
	if raw, err := hex.DecodeString(s); err == nil && len(raw) == 32 {
		return raw, nil
	}
	if raw, err := base64.StdEncoding.DecodeString(s); err == nil && len(raw) == 32 {
		return raw, nil
	}
	return nil, errKeyFormat
}

var errKeyFormat = errors.New("密钥格式无效，需为 32 字节的 hex 或 base64")

// sealSecret 加密连接密钥；空值保持为空，已加密值幂等返回。
// 加密不可用时返回错误，调用方必须中止持久化，禁止回退为明文落盘。
func sealSecret(s string) (string, error) {
	if s == "" {
		return s, nil
	}
	key, err := relaySecretKey()
	if err != nil {
		return "", fmt.Errorf("静态加密密钥不可用: %w", err)
	}
	return sealWithKey(key, s)
}

func sealWithKey(key []byte, s string) (string, error) {
	if s == "" || strings.HasPrefix(s, secretEncPrefix) {
		return s, nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := gcm.Seal(nonce, nonce, []byte(s), nil)
	return secretEncPrefix + base64.StdEncoding.EncodeToString(out), nil
}

// openSecret 解密连接密钥；历史明文值原样返回。
func openSecret(s string) string {
	if s == "" || !strings.HasPrefix(s, secretEncPrefix) {
		return s
	}
	key, err := relaySecretKey()
	if err != nil {
		GetMyLog().Warn("连接密钥解密不可用: %v", err)
		return ""
	}
	return openWithKey(key, s)
}

func openWithKey(key []byte, s string) string {
	plain, ok := openWithKeyQuiet(key, s)
	if !ok && s != "" && strings.HasPrefix(s, secretEncPrefix) {
		GetMyLog().Warn("连接密钥解密失败，请重新配置")
	}
	return plain
}

// openWithKeyQuiet 解密密钥但不写日志，供日志脱敏等已持有日志锁的路径使用。
func openWithKeyQuiet(key []byte, s string) (string, bool) {
	if s == "" || !strings.HasPrefix(s, secretEncPrefix) {
		return s, true
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, secretEncPrefix))
	if err != nil {
		return "", false
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", false
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", false
	}
	if len(raw) < gcm.NonceSize() {
		return "", false
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	if err != nil {
		return "", false
	}
	return string(plain), true
}
