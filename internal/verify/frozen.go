package verify

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

// SignedFixture checks an edition fixture at a simulated instant. Its keys
// are unsuitable for authorizing any live operation.
func SignedFixture(raw, key []byte, typ string, at time.Time) (payload map[string]any, ok bool) {
	defer func() {
		if recover() != nil {
			payload = nil
			ok = false
		}
	}()
	k := parse(key).(object)
	if k["typ"] != typ {
		return nil, false
	}
	s := parse(raw).(object)
	if !detached(s, k, at) {
		return nil, false
	}
	return s["payload"].(object), true
}
func FixtureShape(raw, definition []byte) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	s, e := compile(parse(definition))
	return e == nil && s.Validate(parse(raw)) == nil
}

// ProfileFiles returns an authenticated snapshot for the isolated M2 installer.
// Neither the migration order nor an executable filename comes from the caller.
func ProfileFiles(root string) (data map[string][]byte, err error) {
	defer func() {
		if recover() != nil {
			data = nil
			err = errors.New("invalid M2 edition")
		}
	}()
	pin, e := os.ReadFile(filepath.Join(root, "SHA256SUMS"))
	if e != nil || digest(pin) != manifestPin {
		return nil, errors.New("untrusted M2 profile")
	}
	f := readTree(root)
	require(digest(f["SHA256SUMS"]) == manifestPin && manifest(f, "") == 1297, "manifest")
	return f, nil
}
