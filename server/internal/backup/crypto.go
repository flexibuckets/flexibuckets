package backup

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"strings"
)

// The file format is v1's (src/lib/backup-crypto.ts), so backups move
// both ways between v1 and v2: base64 of
// "FLEXIBAK" | format 1 | salt(32) | iv(16) | GCM tag(16) | ciphertext,
// AES-256-GCM with a 16-byte IV, key = PBKDF2-SHA512(keyword, salt, 100k).
const (
	magic      = "FLEXIBAK"
	format     = 1
	saltLen    = 32
	ivLen      = 16
	tagLen     = 16
	iterations = 100_000
	headerLen  = len(magic) + 1
)

var (
	ErrNotBackup = errors.New("This is not a FlexiBuckets backup")
	ErrKeyword   = errors.New("Wrong keyword, or the backup is damaged")
)

func gcm(keyword string, salt []byte) (cipher.AEAD, error) {
	key, err := pbkdf2.Key(sha512.New, keyword, salt, iterations, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithNonceSize(block, ivLen)
}

func Encrypt(plain []byte, keyword string) (string, error) {
	salt, iv := make([]byte, saltLen), make([]byte, ivLen)
	_, _ = rand.Read(salt)
	_, _ = rand.Read(iv)
	aead, err := gcm(keyword, salt)
	if err != nil {
		return "", err
	}
	sealed := aead.Seal(nil, iv, plain, nil) // ciphertext | tag
	ct, tag := sealed[:len(sealed)-tagLen], sealed[len(sealed)-tagLen:]
	var b bytes.Buffer
	b.Grow(headerLen + saltLen + ivLen + tagLen + len(ct))
	b.WriteString(magic)
	b.WriteByte(format)
	b.Write(salt)
	b.Write(iv)
	b.Write(tag)
	b.Write(ct)
	return base64.StdEncoding.EncodeToString(b.Bytes()), nil
}

func Decrypt(encoded, keyword string) ([]byte, error) {
	buf, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(encoded), ""))
	if err != nil || len(buf) < headerLen+saltLen+ivLen+tagLen || string(buf[:len(magic)]) != magic {
		return nil, ErrNotBackup
	}
	if buf[len(magic)] != format {
		return nil, errors.New("This backup was made by a newer version of FlexiBuckets")
	}
	p := buf[headerLen:]
	salt, iv, tag, ct := p[:saltLen], p[saltLen:saltLen+ivLen], p[saltLen+ivLen:saltLen+ivLen+tagLen], p[saltLen+ivLen+tagLen:]
	aead, err := gcm(keyword, salt)
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, iv, append(append([]byte{}, ct...), tag...), nil)
	if err != nil {
		return nil, ErrKeyword
	}
	return plain, nil
}
