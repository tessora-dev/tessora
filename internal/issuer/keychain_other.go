//go:build !darwin || !cgo

package issuer

import "errors"

func keychainItem(int, *[32]byte, *[32]byte) error { return errors.New("macos_keychain_unavailable") }
