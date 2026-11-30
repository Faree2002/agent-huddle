package update

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/crypto/blake2b"
)

// testKey is a throwaway minisign key pair generated for one test.
type testKey struct {
	id   [8]byte
	priv ed25519.PrivateKey
	pub  *PublicKey
	file string // .pub file contents
}

func newTestKey(t *testing.T) *testKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k := &testKey{priv: priv}
	if _, err := rand.Read(k.id[:]); err != nil {
		t.Fatal(err)
	}
	raw := append(append([]byte("Ed"), k.id[:]...), pub...)
	k.file = fmt.Sprintf("untrusted comment: minisign public key %X\n%s\n", k.id, base64.StdEncoding.EncodeToString(raw))
	if k.pub, err = ParsePublicKey(k.file); err != nil {
		t.Fatal(err)
	}
	return k
}

// sign produces a .minisig file like `minisign -S` (alg "ED", prehashed) or the legacy "Ed".
func (k *testKey) sign(msg []byte, alg string) []byte {
	return k.signAs(msg, alg, k.id, "timestamp:1764374400\tfile:SHA256SUMS.txt\thashed")
}

func (k *testKey) signAs(msg []byte, alg string, id [8]byte, trusted string) []byte {
	signed := msg
	if alg == "ED" {
		h := blake2b.Sum512(msg)
		signed = h[:]
	}
	sig := ed25519.Sign(k.priv, signed)
	global := ed25519.Sign(k.priv, append(append([]byte(nil), sig...), trusted...))
	line := append(append([]byte(alg), id[:]...), sig...)
	return []byte(fmt.Sprintf("untrusted comment: signature from minisign secret key\r\n%s\r\ntrusted comment: %s\r\n%s\r\n",
		base64.StdEncoding.EncodeToString(line), trusted, base64.StdEncoding.EncodeToString(global)))
}

func TestVerifyAcceptsBothMinisignFormats(t *testing.T) {
	k := newTestKey(t)
	msg := []byte("abc  AgentHuddle-Setup-9.0.0.exe\n")
	for _, alg := range []string{"ED", "Ed"} {
		if err := k.pub.Verify(msg, k.sign(msg, alg)); err != nil {
			t.Errorf("%s: %v", alg, err)
		}
	}
}

func TestVerifyRejects(t *testing.T) {
	k := newTestKey(t)
	other := newTestKey(t)
	msg := []byte("abc  AgentHuddle-Setup-9.0.0.exe\n")
	good := k.sign(msg, "ED")
	cases := []struct {
		name string
		key  *PublicKey
		msg  []byte
		sig  []byte
		want error
	}{
		{"no signature", k.pub, msg, nil, ErrNoSignature},
		{"no public key", &PublicKey{}, msg, good, ErrNoPublicKey},
		{"altered message", k.pub, []byte("abd  AgentHuddle-Setup-9.0.0.exe\n"), good, ErrBadSignature},
		{"garbage", k.pub, msg, []byte("untrusted comment: x\nnot base64\ntrusted comment: y\nz\n"), ErrBadSignature},
		{"other key", k.pub, msg, other.sign(msg, "ED"), ErrWrongKey},
		{"other key forging our key id", k.pub, msg, other.signAs(msg, "ED", k.id, "t"), ErrBadSignature},
		{"altered trusted comment", k.pub, msg, k.signWithForgedComment(msg), ErrBadSignature},
		{"truncated", k.pub, msg, good[:40], ErrBadSignature},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := c.key.Verify(c.msg, c.sig); !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
		})
	}
}

// signWithForgedComment signs correctly but then swaps the trusted comment.
func (k *testKey) signWithForgedComment(msg []byte) []byte {
	s := string(k.sign(msg, "ED"))
	return []byte(strings.Replace(s, "file:SHA256SUMS.txt", "file:otro.txt", 1))
}

func TestParsePublicKey(t *testing.T) {
	if _, err := ParsePublicKey(""); !errors.Is(err, ErrNoPublicKey) {
		t.Errorf("empty: %v", err)
	}
	if _, err := ParsePublicKey("untrusted comment: nothing here\n"); !errors.Is(err, ErrNoPublicKey) {
		t.Errorf("comment only: %v", err)
	}
	if _, err := ParsePublicKey("RWQ="); err == nil {
		t.Error("short key accepted")
	}
	k := newTestKey(t)
	pk, err := ParsePublicKey(k.file)
	if err != nil || pk.ID != k.id {
		t.Fatalf("%v %X", err, pk)
	}
}

// The committed minisign.pub is either still empty (every update rejected) or a valid key: a
// malformed file would ship a binary that can never update, so it fails here first.
func TestEmbeddedPublicKeyFileIsEmptyOrValid(t *testing.T) {
	_, err := EmbeddedPublicKey()
	if err != nil && !errors.Is(err, ErrNoPublicKey) {
		t.Fatalf("internal/update/minisign.pub: %v", err)
	}
}

// BLAKE2b-512("abc") from RFC 7693, appendix A: the prehash minisign uses.
func TestBlake2bVector(t *testing.T) {
	h := blake2b.Sum512([]byte("abc"))
	want := "ba80a53f981c4d0d6a2797b69f12f6e94c212f14685ac4b74b12bb6fdbffa2d17d87c5392aab792dc252d5de4533cc9518d38aa8dbf1925ab92386edd4009923"
	if got := fmt.Sprintf("%x", h); got != want {
		t.Fatalf("got %s", got)
	}
}
