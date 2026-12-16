// Package crypto holds the secrets handling that must stay byte-compatible with
// FlexiBuckets v1 (src/lib/encryption.ts, src/lib/api/hash.ts), so existing
// databases keep working after an in-place upgrade.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

const (
	// Prefix marks an encrypted value, exactly as in v1.
	Prefix = "enc:"
	keyLen = 32
	// v1 uses a 16-byte IV with AES-GCM. Go's default GCM nonce is 12 bytes,
	// so the cipher must be built with NewGCMWithNonceSize(block, 16).
	ivLen = 16
	// BcryptCost matches bcrypt.hash(password, 10) in v1.
	BcryptCost = 10
)

var ErrInvalidFormat = errors.New("crypto: invalid encrypted value format")

// Cipher encrypts and decrypts credential fields with the ENCRYPTION_KEY.
type Cipher struct {
	aead cipher.AEAD
}

// NewCipher takes the base64 ENCRYPTION_KEY (32 bytes once decoded).
func NewCipher(base64Key string) (*Cipher, error) {
	key, err := base64.StdEncoding.DecodeString(base64Key)
	if err != nil {
		return nil, fmt.Errorf("crypto: ENCRYPTION_KEY is not valid base64: %w", err)
	}
	if len(key) != keyLen {
		return nil, fmt.Errorf("crypto: ENCRYPTION_KEY must be %d bytes (base64 encoded), got %d", keyLen, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithNonceSize(block, ivLen)
	if err != nil {
		return nil, err
	}
	return &Cipher{aead: aead}, nil
}

// IsEncrypted reports whether v carries the encrypted-value prefix.
func IsEncrypted(v string) bool { return strings.HasPrefix(v, Prefix) }

// Encrypt returns "enc:<iv>:<tag>:<ciphertext>" (each part base64). Like v1, an
// empty or already-encrypted value is returned unchanged.
func (c *Cipher) Encrypt(plaintext string) (string, error) {
	if plaintext == "" || IsEncrypted(plaintext) {
		return plaintext, nil
	}
	iv := make([]byte, ivLen)
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	sealed := c.aead.Seal(nil, iv, []byte(plaintext), nil)
	tagStart := len(sealed) - c.aead.Overhead()
	ct, tag := sealed[:tagStart], sealed[tagStart:]
	enc := base64.StdEncoding
	return Prefix + enc.EncodeToString(iv) + ":" + enc.EncodeToString(tag) + ":" + enc.EncodeToString(ct), nil
}

// Decrypt reverses Encrypt. Like v1, a value without the prefix is returned
// unchanged (rows written before encryption was introduced).
func (c *Cipher) Decrypt(value string) (string, error) {
	if value == "" || !IsEncrypted(value) {
		return value, nil
	}
	parts := strings.Split(strings.TrimPrefix(value, Prefix), ":")
	if len(parts) != 3 {
		return "", ErrInvalidFormat
	}
	enc := base64.StdEncoding
	iv, err1 := enc.DecodeString(parts[0])
	tag, err2 := enc.DecodeString(parts[1])
	ct, err3 := enc.DecodeString(parts[2])
	if err := errors.Join(err1, err2, err3); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidFormat, err)
	}
	if len(iv) != ivLen || len(tag) != c.aead.Overhead() {
		return "", ErrInvalidFormat
	}
	pt, err := c.aead.Open(nil, iv, append(ct, tag...), nil)
	if err != nil {
		return "", fmt.Errorf("crypto: decrypt failed (wrong ENCRYPTION_KEY?): %w", err)
	}
	return string(pt), nil
}

// HashAPIKey is the sha256 hex digest stored in ApiKey.hashedKey.
func HashAPIKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// CredentialHash matches computeCredentialHash in v1: sha256("bucket:access:secret").
func CredentialHash(bucket, accessKey, secretKey string) string {
	return HashAPIKey(bucket + ":" + accessKey + ":" + secretKey)
}

// HashPassword bcrypt-hashes a password with the v1 cost.
func HashPassword(password string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(password), BcryptCost)
	return string(h), err
}

// CheckPassword verifies a password against a bcrypt hash made by v1
// (bcryptjs, $2a/$2b) or v2.
func CheckPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}
