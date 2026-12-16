// Package ids makes primary keys for tables v1 created with Prisma's cuid().
// Prisma generates those ids in the client, so v2 must too. The format only
// needs to be a unique string; this one looks like a cuid (c + 24 base36 chars)
// and is fully random.
package ids

import (
	"crypto/rand"
	"math/big"
)

const alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"

var base = big.NewInt(int64(len(alphabet)))

// New returns a new random id such as "c9k2m0x7...".
func New() string {
	b := make([]byte, 25)
	b[0] = 'c'
	for i := 1; i < len(b); i++ {
		n, err := rand.Int(rand.Reader, base)
		if err != nil {
			panic(err) // crypto/rand does not fail on supported platforms
		}
		b[i] = alphabet[n.Int64()]
	}
	return string(b)
}
