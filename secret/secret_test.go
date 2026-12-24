package secret_test

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/secret"

	"golang.org/x/crypto/bcrypt"
)

const password = "correct horse"

func TestPasswords(t *testing.T) {
	current := secret.HashPassword(password)
	raw, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	const weak = "$argon2id$v=19$m=64,t=1,p=1$YWJjZGVmZ2hpamtsbW5vcA$"
	for hash, old := range map[string]bool{current: false, string(raw): true} {
		if !secret.CheckPassword(password, hash) || secret.CheckPassword("battery staple", hash) || secret.IsOldPassword(hash) != old {
			t.Error(hash)
		}
	}
	if !secret.IsOldPassword(weak) || secret.HashPassword(password) == current {
		t.Error("a weak hash is not old, or two hashes are equal")
	}
}

func TestADamagedHashNeverMatches(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(old)
	whole := secret.HashPassword(password)
	damaged := []string{
		"text", "$2a$10$short",
		whole[:strings.LastIndex(whole, "$")+1], // without the key
		strings.Replace(whole, "t=2", "t=0", 1), strings.Replace(whole, "p=1", "p=0", 1),
	}
	for _, hash := range damaged {
		if secret.CheckPassword(password, hash) || secret.CheckPassword("", hash) {
			t.Errorf("%s matches", hash)
		}
	}
	if got := strings.Count(logs.String(), "level=ERROR"); got != 2*len(damaged) {
		t.Errorf("%d lines:\n%s", got, &logs)
	}
}

func TestAnUnknownUserNeedsTheSameTime(t *testing.T) {
	hash := secret.HashPassword(password)
	secret.CheckPassword(password, "") // the first call makes the hash
	measure := func(hash string) time.Duration {
		began := time.Now()
		for range 5 {
			if secret.CheckPassword("wrong", hash) {
				t.Error("match")
			}
		}
		return time.Since(began)
	}
	if known, unknown := measure(hash), measure(""); unknown < known/3 || known < unknown/3 {
		t.Errorf("known: %s, unknown: %s", known, unknown)
	}
	if secret.CheckPassword("", "") {
		t.Error("an unknown user signs in")
	}
}

func TestAToken(t *testing.T) {
	if got := secret.HashToken("abc"); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Error(got)
	}
}

func TestAttempts(t *testing.T) {
	a := gussettest.New(t, func(struct{}) gusset.App { return gusset.App{} })
	type key struct{ Email, Address string }
	attempts := secret.NewAttempts[key](a.Get[*gusset.Clock](), 10, 10*time.Minute)
	ann, bob := key{"ann@example.com", "198.51.100.7"}, key{"ann@example.com", "198.51.100.8"}
	refused := func(k key) bool {
		err := attempts.Take(k)
		if err == nil {
			return false
		}
		if e, ok := errors.AsType[*apperr.Error](err); !ok || e.Kind != apperr.KindTooManyRequests || e.RetryAfter != time.Minute {
			t.Errorf("%#v", err)
		}
		return true
	}
	var together sync.WaitGroup
	var permitted atomic.Int32
	for range 100 {
		together.Go(func() {
			if attempts.Take(ann) == nil {
				permitted.Add(1)
			}
		})
	}
	together.Wait()
	if permitted.Load() != 10 || !refused(ann) || refused(bob) {
		t.Errorf("%d of 100 attempts at the same moment", permitted.Load())
	}
	a.Advance(time.Minute)
	if refused(ann) || !refused(ann) {
		t.Error("not one attempt after a minute")
	}
	attempts.Forget(ann)
	for range 10 {
		if refused(ann) {
			t.Error("a correct attempt does not remove the count")
		}
	}
}
