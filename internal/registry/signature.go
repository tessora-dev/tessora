package registry

import (
	"crypto/ed25519"
	"encoding/hex"
)

// This disposable development key signs the ASCII lock digest of the two
// bundled manifests. No private key or production identity is distributed.
func signed(cat *Catalog) bool {
	pub, _ := hex.DecodeString("9ae6b774a0699cee3f9339a137faf35020c1b0624c0f2bf5081c30869d90e928")
	sig, _ := hex.DecodeString("31b309c9b6eeaf4ee84a25f01900f9ba5d7e6d3d45a22e4652c61fc89f01bee88da130472ed8ccf6fd49957209c4bbb776bf2e090a8089f344f212f101276003")
	lock := map[string]string{}
	for k, c := range cat.Providers {
		lock[k] = c.Digest
	}
	digest, err := Digest(lock)
	return err == nil && ed25519.Verify(pub, []byte(digest), sig)
}
