package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// AgentTokenPrefix marks agent credentials so secret scanners can spot leaks.
const AgentTokenPrefix = "snt_"

// randomHex returns n random bytes as hex. crypto/rand.Read never fails on
// supported platforms; it aborts the program instead.
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// HashToken digests a high-entropy random token. A fast hash is appropriate
// here because 256 random bits cannot be brute forced, unlike a password.
func HashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// NewAgentToken returns a fresh credential and its displayable prefix.
func NewAgentToken() (token, prefix string) {
	token = AgentTokenPrefix + randomHex(32)
	return token, token[:len(AgentTokenPrefix)+8]
}

// LooksLikeAgentToken rejects obvious garbage before touching the database.
func LooksLikeAgentToken(t string) bool {
	return strings.HasPrefix(t, AgentTokenPrefix) && len(t) == len(AgentTokenPrefix)+64
}
