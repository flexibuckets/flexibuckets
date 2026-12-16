package crypto

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

type fixtures struct {
	EncryptionKey string `json:"encryptionKey"`
	Encrypted     []struct {
		Plaintext  string `json:"plaintext"`
		Ciphertext string `json:"ciphertext"`
	} `json:"encrypted"`
	Bcrypt []struct {
		Password string `json:"password"`
		Hash     string `json:"hash"`
	} `json:"bcrypt"`
	APIKeys []struct {
		Key    string `json:"key"`
		Hashed string `json:"hashed"`
	} `json:"apiKeys"`
	CredentialHashes []struct {
		Bucket    string `json:"bucket"`
		AccessKey string `json:"accessKey"`
		SecretKey string `json:"secretKey"`
		Hash      string `json:"hash"`
	} `json:"credentialHashes"`
}

func loadFixtures(t *testing.T) fixtures {
	t.Helper()
	b, err := os.ReadFile("testdata/v1-fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixtures
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestDecryptsV1Ciphertext(t *testing.T) {
	f := loadFixtures(t)
	c, err := NewCipher(f.EncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Encrypted) == 0 {
		t.Fatal("no encryption fixtures")
	}
	for _, fx := range f.Encrypted {
		got, err := c.Decrypt(fx.Ciphertext)
		if err != nil {
			t.Fatalf("decrypt %q: %v", fx.Ciphertext, err)
		}
		if got != fx.Plaintext {
			t.Errorf("decrypt = %q, want %q", got, fx.Plaintext)
		}
	}
}

func TestRoundTripAndFormat(t *testing.T) {
	f := loadFixtures(t)
	c, _ := NewCipher(f.EncryptionKey)
	for _, pt := range []string{"a", "secret/with:colons", "日本語"} {
		ct, err := c.Encrypt(pt)
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.Split(strings.TrimPrefix(ct, Prefix), ":")
		if !IsEncrypted(ct) || len(parts) != 3 {
			t.Fatalf("bad format %q", ct)
		}
		if iv, _ := base64.StdEncoding.DecodeString(parts[0]); len(iv) != 16 {
			t.Fatalf("iv length %d, want 16 (v1 compat)", len(iv))
		}
		back, err := c.Decrypt(ct)
		if err != nil || back != pt {
			t.Fatalf("round trip %q -> %q (%v)", pt, back, err)
		}
	}
}

func TestPassthroughAndErrors(t *testing.T) {
	f := loadFixtures(t)
	c, _ := NewCipher(f.EncryptionKey)
	for _, v := range []string{"", "plain-legacy-value"} {
		if got, err := c.Decrypt(v); err != nil || got != v {
			t.Errorf("Decrypt(%q) = %q, %v; want passthrough", v, got, err)
		}
	}
	if got, _ := c.Encrypt(f.Encrypted[0].Ciphertext); got != f.Encrypted[0].Ciphertext {
		t.Error("Encrypt should not double-encrypt")
	}
	if _, err := c.Decrypt("enc:bad"); err == nil {
		t.Error("expected format error")
	}
	other, _ := NewCipher(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if _, err := other.Decrypt(f.Encrypted[0].Ciphertext); err == nil {
		t.Error("expected failure with wrong key")
	}
	if _, err := NewCipher(base64.StdEncoding.EncodeToString(make([]byte, 16))); err == nil {
		t.Error("expected error for short key")
	}
}

func TestV1PasswordsVerify(t *testing.T) {
	f := loadFixtures(t)
	for _, fx := range f.Bcrypt {
		if !CheckPassword(fx.Hash, fx.Password) {
			t.Errorf("v1 hash for %q did not verify", fx.Password)
		}
		if CheckPassword(fx.Hash, fx.Password+"x") {
			t.Errorf("wrong password verified for %q", fx.Password)
		}
	}
}

func TestHashes(t *testing.T) {
	f := loadFixtures(t)
	for _, fx := range f.APIKeys {
		if got := HashAPIKey(fx.Key); got != fx.Hashed {
			t.Errorf("HashAPIKey(%q) = %s, want %s", fx.Key, got, fx.Hashed)
		}
	}
	for _, fx := range f.CredentialHashes {
		if got := CredentialHash(fx.Bucket, fx.AccessKey, fx.SecretKey); got != fx.Hash {
			t.Errorf("CredentialHash = %s, want %s", got, fx.Hash)
		}
	}
}
