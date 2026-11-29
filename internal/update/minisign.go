package update

import (
	"bytes"
	"crypto/ed25519"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/blake2b"
)

// releasePublicKey is the minisign public key whose secret half signs SHA256SUMS.txt in the
// release workflow. The author generates the pair with `minisign -G` and commits the public
// file here. While this file holds no key, every update is rejected (fail closed).
//
//go:embed minisign.pub
var releasePublicKey string

// Signature errors. All of them mean "do not install".
var (
	ErrNoPublicKey  = errors.New("esta compilación no trae la clave pública de las releases: no se instala ninguna actualización")
	ErrNoSignature  = errors.New("la versión no trae SHA256SUMS.txt.minisig: no se instala sin firma")
	ErrBadSignature = errors.New("la firma de SHA256SUMS.txt no es válida: no se instala")
	ErrWrongKey     = errors.New("SHA256SUMS.txt está firmado con otra clave: no se instala")
)

// PublicKey is a minisign Ed25519 public key.
type PublicKey struct {
	ID  [8]byte
	Key ed25519.PublicKey
}

// ParsePublicKey reads a minisign public key: the contents of a .pub file ("untrusted comment:"
// line plus the base64 line) or the base64 line alone. Empty input returns ErrNoPublicKey.
func ParsePublicKey(s string) (*PublicKey, error) {
	var line string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "untrusted comment:") || strings.HasPrefix(l, "#") {
			continue
		}
		line = l
		break
	}
	if line == "" {
		return nil, ErrNoPublicKey
	}
	raw, err := base64.StdEncoding.DecodeString(line)
	if err != nil || len(raw) != 2+8+ed25519.PublicKeySize || string(raw[:2]) != "Ed" {
		return nil, errors.New("clave pública minisign inválida")
	}
	pk := &PublicKey{Key: ed25519.PublicKey(append([]byte(nil), raw[10:]...))}
	copy(pk.ID[:], raw[2:10])
	return pk, nil
}

// EmbeddedPublicKey returns the key compiled into this binary (ErrNoPublicKey when none).
func EmbeddedPublicKey() (*PublicKey, error) { return ParsePublicKey(releasePublicKey) }

// maxSigSize bounds the .minisig file; a real one is under 400 bytes.
const maxSigSize = 4 << 10

// Verify checks a minisign signature (the contents of a .minisig file) over msg. It accepts the
// prehashed format ("ED", BLAKE2b-512, the default of minisign ≥ 0.10) and the legacy one ("Ed"),
// and also checks the global signature over the trusted comment, as minisign does.
func (pk *PublicKey) Verify(msg, sig []byte) error {
	if pk == nil || len(pk.Key) != ed25519.PublicKeySize {
		return ErrNoPublicKey
	}
	if len(sig) == 0 {
		return ErrNoSignature
	}
	if len(sig) > maxSigSize {
		return ErrBadSignature
	}
	lines := strings.Split(strings.ReplaceAll(string(sig), "\r", ""), "\n")
	if len(lines) < 4 || !strings.HasPrefix(lines[0], "untrusted comment:") {
		return ErrBadSignature
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[1]))
	if err != nil || len(raw) != 2+8+ed25519.SignatureSize {
		return ErrBadSignature
	}
	alg, keyID, signature := string(raw[:2]), raw[2:10], raw[10:]
	if !bytes.Equal(keyID, pk.ID[:]) {
		return ErrWrongKey
	}
	signed := msg
	switch alg {
	case "ED":
		h := blake2b.Sum512(msg)
		signed = h[:]
	case "Ed":
	default:
		return ErrBadSignature
	}
	if !ed25519.Verify(pk.Key, signed, signature) {
		return ErrBadSignature
	}
	const tcPrefix = "trusted comment: "
	if !strings.HasPrefix(lines[2], tcPrefix) {
		return ErrBadSignature
	}
	trusted := strings.TrimPrefix(lines[2], tcPrefix)
	global, err := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[3]))
	if err != nil || len(global) != ed25519.SignatureSize {
		return ErrBadSignature
	}
	if !ed25519.Verify(pk.Key, append(append([]byte(nil), signature...), trusted...), global) {
		return fmt.Errorf("%w (comentario de confianza alterado)", ErrBadSignature)
	}
	return nil
}
