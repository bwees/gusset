// Package secret has the small parts of a sign-in where an error is a security problem: the hash of a password, the hash of a
// token, and a limit for wrong attempts.
package secret

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"runtime"
	"strings"
	"sync"

	"github.com/alexedwards/argon2id"
	"golang.org/x/crypto/bcrypt"
)

const (
	bcryptPrefix = "$2"
	minKeyLength = 16
)

var (
	owasp = argon2id.Params{Memory: 19 * 1024, Iterations: 2, Parallelism: 1, SaltLength: 16, KeyLength: 32}

	// slots permits one hash for each CPU, because each one needs 19 MB.
	slots = make(chan struct{}, runtime.GOMAXPROCS(0))

	nobody = sync.OnceValue(func() string { return HashPassword(rand.Text()) })

	errDamaged = errors.New("the hash is not complete")
)

// HashToken is SHA-256. Store it in the database, so that a backup has no usable token. It is only for a random token, such as
// one from rand.Text. For the password of a person, use HashPassword.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// HashPassword is Argon2id with the values of OWASP. It needs about 20 ms.
func HashPassword(password string) string {
	defer takeSlot()()
	hash, err := argon2id.CreateHash(password, &owasp)
	if err != nil {
		panic(err) // the system has no random numbers
	}
	return hash
}

// CheckPassword returns false for an empty hash, which is an unknown user, after the same time. So an attacker cannot find out
// who has an account. It also knows the hashes of bcrypt, but they need a different time. A damaged hash never matches, and
// writes a log line.
func CheckPassword(password, hash string) bool {
	unknown := hash == ""
	if unknown {
		hash = nobody()
	}
	defer takeSlot()()
	match, err := compare(password, hash)
	if err != nil {
		slog.Error("the hash of a password is damaged", "error", err)
	}
	return match && !unknown
}

func compare(password, hash string) (bool, error) {
	if strings.HasPrefix(hash, bcryptPrefix) {
		err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return false, nil
		}
		return err == nil, err
	}
	p, _, _, err := argon2id.DecodeHash(hash)
	if err != nil {
		return false, err
	}
	if p.Iterations == 0 || p.Parallelism == 0 || p.KeyLength < minKeyLength { // the library panics
		return false, errDamaged
	}
	return argon2id.ComparePasswordAndHash(password, hash)
}

// IsOldPassword reports whether HashPassword makes a better hash now. Replace the hash after the next correct password.
func IsOldPassword(hash string) bool {
	p, _, _, err := argon2id.DecodeHash(hash)
	return err != nil || *p != owasp
}

func takeSlot() (free func()) {
	slots <- struct{}{}
	return func() { <-slots }
}
