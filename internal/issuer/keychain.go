package issuer

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
)

var (
	ErrKeychainExpected = errors.New("invalid_expected_key")
	ErrKeychainMismatch = errors.New("keychain_public_mismatch")
	ErrKeychainBinding  = errors.New("keychain_binding_invalid")
)

type itemStore func(int, *[32]byte, *[32]byte) error

const (
	createItem   = 1
	readMetadata = 2
	readSecret   = 3
)

func KeychainPublic(create bool) (ed25519.PublicKey, error) {
	return publicItem(create, keychainItem)
}

func publicItem(create bool, item itemStore) (ed25519.PublicKey, error) {
	var expected, stored [32]byte
	if create {
		var seed [32]byte
		defer clear(seed[:])
		if _, err := rand.Read(seed[:]); err != nil {
			return nil, errors.New("random_unavailable")
		}
		key := ed25519.NewKeyFromSeed(seed[:])
		copy(expected[:], key[ed25519.SeedSize:])
		clear(key)
		if err := item(createItem, &seed, &expected); err != nil {
			return nil, err
		}
	}
	if err := item(readMetadata, &stored, nil); err != nil {
		return nil, err
	}
	if (create && expected != stored) || !validPolicyKey(hex.EncodeToString(stored[:])) {
		return nil, errors.New("keychain_metadata_invalid")
	}
	return ed25519.PublicKey(stored[:]), nil
}

// CheckKeychainControl derives the public key after explicit local access.
// It emits neither a signature nor private material. An approver must
// observe the check independently and authenticate the expected key.
func CheckKeychainControl(expected string) error { return checkControl(expected, keychainItem) }

func checkControl(expected string, item itemStore) error {
	if !validPolicyKey(expected) {
		return ErrKeychainExpected
	}
	pub, err := publicItem(false, item)
	if err != nil {
		return err
	}
	if hex.EncodeToString(pub) != expected {
		return ErrKeychainMismatch
	}
	var seed [32]byte
	defer clear(seed[:])
	if err := item(readSecret, &seed, nil); err != nil {
		return err
	}
	key := ed25519.NewKeyFromSeed(seed[:])
	defer clear(key)
	if !bytes.Equal(key[ed25519.SeedSize:], pub) {
		return ErrKeychainBinding
	}
	return nil
}

// SignKeychain is restricted to the 0.6.2 candidate protocol. The caller
// checks current authorization and verifies the registry before entry.
func SignKeychain(publicHex string, message []byte) (string, error) {
	return signItem(publicHex, message, keychainItem)
}

func signItem(publicHex string, message []byte, item itemStore) (string, error) {
	msg := bytes.Clone(message)
	if len(msg) != len(agentPrefix)+65 || !bytes.HasPrefix(msg, []byte(agentPrefix)) || msg[len(msg)-1] != '\n' || !agentHex32(string(msg[len(agentPrefix):len(msg)-1])) {
		return "", errors.New("keychain_request_invalid")
	}
	return signValidatedItem(publicHex, msg, item)
}

const manifest063 = "2a8ba9765158c6b3deb7629e85df4f635c1b85fc77e9fbb187da8dac2c8d3e7d"
const registry063 = "d312fa8d0f77fd744229de0f70e0c259e87162d81ad7ac6d71aabc83b7a283a7"

// Same direct parent as internal/verify.editionArchivePin.
const editionArchivePin = "a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a"

// SignKeychain063 uses issuer-01 only for the pinned 0.6.3 candidate.
// The caller must check independent approval and verify the registry first.
func SignKeychain063(publicHex string, message []byte) (string, error) {
	return signItem063(publicHex, message, manifest063, registry063, keychainItem)
}

func signItem063(publicHex string, message []byte, manifest, registry string, item itemStore) (string, error) {
	if !agentHex32(manifest) || !agentHex32(registry) {
		return "", errors.New("keychain_request_invalid")
	}
	expected := []byte("tessora/candidate/v1\n0.6.3\n" + manifest + "\n" + editionArchivePin + "\n" + registry + "\n")
	if !bytes.Equal(message, expected) {
		return "", errors.New("keychain_request_invalid")
	}
	return signValidatedItem(publicHex, expected, item)
}

func signValidatedItem(publicHex string, msg []byte, item itemStore) (string, error) {
	if !validPolicyKey(publicHex) {
		return "", errors.New("keychain_request_invalid")
	}
	pub, err := publicItem(false, item)
	if err != nil {
		return "", err
	}
	if hex.EncodeToString(pub) != publicHex {
		return "", ErrKeychainMismatch
	}
	var seed [32]byte
	defer clear(seed[:])
	if err := item(readSecret, &seed, nil); err != nil {
		return "", err
	}
	key := ed25519.NewKeyFromSeed(seed[:])
	defer clear(key)
	if !bytes.Equal(key[ed25519.SeedSize:], pub) {
		return "", ErrKeychainBinding
	}
	sig := ed25519.Sign(key, msg)
	if !ed25519.Verify(pub, msg, sig) {
		return "", errors.New("keychain_signature_invalid")
	}
	return hex.EncodeToString(sig), nil
}
