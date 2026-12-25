package auth

import (
	"context"
	"strings"
	"testing"
)

func TestPasswordRoundTrip(t *testing.T) {
	ctx := context.Background()
	a, err := HashPassword(ctx, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := HashPassword(ctx, "correct horse battery")
	if a == b {
		t.Error("hashes must be salted")
	}
	if strings.Contains(a, "horse") || !strings.HasPrefix(a, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("unexpected encoding %q", a)
	}
	for pw, want := range map[string]bool{"correct horse battery": true, "correct horse batterz": false, "": false} {
		if ok, err := VerifyPassword(ctx, pw, a); err != nil || ok != want {
			t.Errorf("verify(%q) = %v, %v", pw, ok, err)
		}
	}
}

func TestVerifyRejectsMalformedHashes(t *testing.T) {
	for _, h := range []string{"", "plaintext", "$argon2i$v=19$m=1,t=1,p=1$AA$AA", "$argon2id$v=1$m=1,t=1,p=1$AA$AA", "$argon2id$v=19$m=x$AA$AA", "$argon2id$v=19$m=8,t=1,p=1$AA$"} {
		if ok, err := VerifyPassword(context.Background(), "x", h); ok || err == nil {
			t.Errorf("hash %q accepted", h)
		}
	}
}

func TestHashingHonoursCancellation(t *testing.T) {
	for range cap(hashSlots) {
		hashSlots <- struct{}{}
	}
	defer func() {
		for range cap(hashSlots) {
			<-hashSlots
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := HashPassword(ctx, "whatever whatever"); err == nil {
		t.Error("expected cancellation while slots are busy")
	}
}

func TestAgentToken(t *testing.T) {
	a, prefix := NewAgentToken()
	b, _ := NewAgentToken()
	if a == b || !LooksLikeAgentToken(a) || !strings.HasPrefix(a, prefix) || len(prefix) != 12 {
		t.Errorf("token %q prefix %q", a, prefix)
	}
	if LooksLikeAgentToken("snt_short") || LooksLikeAgentToken(strings.Repeat("a", 68)) {
		t.Error("garbage accepted")
	}
}
