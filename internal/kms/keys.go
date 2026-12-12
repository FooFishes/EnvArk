// Package kms keeps the KMS keys of projects and performs the four
// operations on them: sign, verify, encrypt and decrypt. Key material never
// leaves the server: it is sealed with the project master key and opened
// only for the duration of one operation.
package kms

import (
	stdcrypto "crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/crypto"
)

// Purposes of a key.
const (
	PurposeSign    = "sign"
	PurposeEncrypt = "encrypt"
)

// Algorithms, in the order the console offers them.
const (
	AlgECDSAP256 = "ecdsa-p256"
	AlgECDSAP384 = "ecdsa-p384"
	AlgRSA2048   = "rsa-2048"
	AlgRSA3072   = "rsa-3072"
	AlgRSA4096   = "rsa-4096"
	AlgAES256GCM = "aes-256-gcm"
)

// Algorithms lists every algorithm with the purpose it serves.
var Algorithms = []struct{ Name, Purpose string }{
	{AlgECDSAP256, PurposeSign},
	{AlgECDSAP384, PurposeSign},
	{AlgRSA2048, PurposeSign},
	{AlgRSA3072, PurposeSign},
	{AlgRSA4096, PurposeSign},
	{AlgAES256GCM, PurposeEncrypt},
}

// PurposeOf is the purpose of an algorithm, "" when unknown.
func PurposeOf(alg string) string {
	for _, a := range Algorithms {
		if a.Name == alg {
			return a.Purpose
		}
	}
	return ""
}

// RSA signature schemes.
const (
	SchemePKCS1v15 = "pkcs1v15"
	SchemePSS      = "pss"
)

// MaxPlaintext bounds what one encrypt call takes; larger data is
// encrypted locally with a data key that is itself encrypted here.
const MaxPlaintext = 64 << 10

// ciphertextPrefix marks ciphertexts of this version.
const ciphertextPrefix = "envark:v1:"

// Errors of the operations; the API turns them into codes.
var (
	ErrDigest     = errors.New("digest must be a SHA-256 digest: 64 hexadecimal characters")
	ErrScheme     = errors.New("scheme must be pkcs1v15 or pss, and only RSA keys take one")
	ErrCiphertext = errors.New("not a ciphertext of this key, or the context differs")
)

// Generated is a new key: its sealed material and public key.
type Generated struct {
	Material  []byte // sealed with the project key
	PublicKey []byte // DER SubjectPublicKeyInfo; nil for symmetric keys
}

// Generate creates key material for alg and seals it for key id.
func Generate(projectKey crypto.Key, id uuid.UUID, alg string) (Generated, error) {
	var raw, pub []byte
	switch alg {
	case AlgECDSAP256, AlgECDSAP384:
		curve := elliptic.P256()
		if alg == AlgECDSAP384 {
			curve = elliptic.P384()
		}
		k, err := ecdsa.GenerateKey(curve, rand.Reader)
		if err != nil {
			return Generated{}, err
		}
		if raw, err = x509.MarshalPKCS8PrivateKey(k); err != nil {
			return Generated{}, err
		}
		if pub, err = x509.MarshalPKIXPublicKey(&k.PublicKey); err != nil {
			return Generated{}, err
		}
	case AlgRSA2048, AlgRSA3072, AlgRSA4096:
		bits := map[string]int{AlgRSA2048: 2048, AlgRSA3072: 3072, AlgRSA4096: 4096}[alg]
		k, err := rsa.GenerateKey(rand.Reader, bits)
		if err != nil {
			return Generated{}, err
		}
		if raw, err = x509.MarshalPKCS8PrivateKey(k); err != nil {
			return Generated{}, err
		}
		if pub, err = x509.MarshalPKIXPublicKey(&k.PublicKey); err != nil {
			return Generated{}, err
		}
	case AlgAES256GCM:
		raw = make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return Generated{}, err
		}
	default:
		return Generated{}, fmt.Errorf("unknown algorithm %q", alg)
	}
	sealed := crypto.Seal(projectKey, raw, materialAAD(id))
	clear(raw)
	return Generated{Material: sealed, PublicKey: pub}, nil
}

func materialAAD(id uuid.UUID) []byte { return []byte("envark/kms-key/v1:" + id.String()) }

// PublicKeyPEM is the public key as a PEM block, "" for symmetric keys.
func PublicKeyPEM(der []byte) string {
	if len(der) == 0 {
		return ""
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

// ParseDigest accepts a SHA-256 digest in hexadecimal, optionally prefixed
// with "sha256:".
func ParseDigest(s string) ([]byte, error) {
	s = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(s), "sha256:"))
	if len(s) != 2*sha256.Size {
		return nil, ErrDigest
	}
	out := make([]byte, sha256.Size)
	for i := range out {
		hi, ok1 := hexVal(s[2*i])
		lo, ok2 := hexVal(s[2*i+1])
		if !ok1 || !ok2 {
			return nil, ErrDigest
		}
		out[i] = hi<<4 | lo
	}
	return out, nil
}

func hexVal(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	}
	return 0, false
}

// schemeFor checks the scheme a caller asked for against the algorithm and
// returns the one to use.
func schemeFor(alg, scheme string) (string, error) {
	isRSA := strings.HasPrefix(alg, "rsa-")
	switch {
	case !isRSA && scheme != "":
		return "", ErrScheme
	case !isRSA:
		return "", nil
	case scheme == "":
		return SchemePKCS1v15, nil
	case scheme == SchemePKCS1v15 || scheme == SchemePSS:
		return scheme, nil
	}
	return "", ErrScheme
}

// open unseals key material for one operation.
func open(projectKey crypto.Key, id uuid.UUID, sealed []byte) ([]byte, error) {
	return crypto.Open(projectKey, sealed, materialAAD(id))
}

// Sign signs a SHA-256 digest. ECDSA signatures are ASN.1 DER, as OpenSSL
// and Cosign expect; RSA signatures use PKCS #1 v1.5 unless PSS is asked for.
func Sign(projectKey crypto.Key, id uuid.UUID, alg string, sealed, digest []byte, scheme string) ([]byte, string, error) {
	scheme, err := schemeFor(alg, scheme)
	if err != nil {
		return nil, "", err
	}
	raw, err := open(projectKey, id, sealed)
	if err != nil {
		return nil, "", err
	}
	defer clear(raw)
	priv, err := x509.ParsePKCS8PrivateKey(raw)
	if err != nil {
		return nil, "", err
	}
	switch k := priv.(type) {
	case *ecdsa.PrivateKey:
		sig, err := ecdsa.SignASN1(rand.Reader, k, digest)
		return sig, "", err
	case *rsa.PrivateKey:
		if scheme == SchemePSS {
			sig, err := rsa.SignPSS(rand.Reader, k, stdcrypto.SHA256, digest, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
			return sig, scheme, err
		}
		sig, err := rsa.SignPKCS1v15(rand.Reader, k, stdcrypto.SHA256, digest)
		return sig, scheme, err
	}
	return nil, "", fmt.Errorf("key %s does not sign", id)
}

// Verify checks a signature over a SHA-256 digest with the public key.
func Verify(alg string, publicKey, digest, sig []byte, scheme string) (bool, error) {
	scheme, err := schemeFor(alg, scheme)
	if err != nil {
		return false, err
	}
	pub, err := x509.ParsePKIXPublicKey(publicKey)
	if err != nil {
		return false, err
	}
	switch k := pub.(type) {
	case *ecdsa.PublicKey:
		return ecdsa.VerifyASN1(k, digest, sig), nil
	case *rsa.PublicKey:
		if scheme == SchemePSS {
			return rsa.VerifyPSS(k, stdcrypto.SHA256, digest, sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash}) == nil, nil
		}
		return rsa.VerifyPKCS1v15(k, stdcrypto.SHA256, digest, sig) == nil, nil
	}
	return false, errors.New("the key does not verify")
}

// contextAAD binds a ciphertext to its key and the caller's context.
func contextAAD(id uuid.UUID, context string) []byte {
	return []byte("envark/kms-data/v1:" + id.String() + ":" + context)
}

// Encrypt seals plaintext with an AES-256-GCM key. The same context must be
// given to decrypt it.
func Encrypt(projectKey crypto.Key, id uuid.UUID, sealed, plaintext []byte, context string) (string, error) {
	raw, err := open(projectKey, id, sealed)
	if err != nil {
		return "", err
	}
	defer clear(raw)
	k, err := crypto.KeyFromBytes(raw)
	if err != nil {
		return "", err
	}
	return ciphertextPrefix + base64.RawURLEncoding.EncodeToString(crypto.Seal(k, plaintext, contextAAD(id, context))), nil
}

// Decrypt opens a ciphertext of Encrypt.
func Decrypt(projectKey crypto.Key, id uuid.UUID, sealed []byte, ciphertext, context string) ([]byte, error) {
	body, ok := strings.CutPrefix(strings.TrimSpace(ciphertext), ciphertextPrefix)
	if !ok {
		return nil, ErrCiphertext
	}
	ct, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return nil, ErrCiphertext
	}
	raw, err := open(projectKey, id, sealed)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	k, err := crypto.KeyFromBytes(raw)
	if err != nil {
		return nil, err
	}
	pt, err := crypto.Open(k, ct, contextAAD(id, context))
	if err != nil {
		return nil, ErrCiphertext
	}
	return pt, nil
}
