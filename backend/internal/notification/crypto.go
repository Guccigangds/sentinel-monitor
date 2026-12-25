package notification

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
)

// Vault encrypts channel configuration at rest with AES-256-GCM.
type Vault struct{ aead cipher.AEAD }

// NewVault requires a 32-byte key.
func NewVault(key []byte) (*Vault, error) {
	if len(key) != 32 {
		return nil, errors.New("encryption key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Vault{aead: aead}, nil
}

// Seal encrypts plaintext and binds it to context, so a ciphertext copied to
// another row does not decrypt there.
func (v *Vault) Seal(plaintext, context []byte) ([]byte, error) {
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return v.aead.Seal(nonce, nonce, plaintext, context), nil
}

// Open reverses Seal.
func (v *Vault) Open(sealed, context []byte) ([]byte, error) {
	n := v.aead.NonceSize()
	if len(sealed) < n {
		return nil, errors.New("ciphertext too short")
	}
	out, err := v.aead.Open(nil, sealed[:n], sealed[n:], context)
	if err != nil {
		return nil, errors.New("cannot decrypt channel configuration: was SENTINEL_ENCRYPTION_KEY changed?")
	}
	return out, nil
}
