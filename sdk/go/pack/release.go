// A publisher signs the complete mapping of task names to local Linux image
// IDs. Operators supply the verification key and approve the envelope separately.
package pack

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"os"
	"regexp"
	"time"

	"filippo.io/edwards25519"
)

const ReleaseVersion = "tessora.pack.release/v1"

type Release struct {
	API          string            `json:"apiVersion"`
	Publisher    string            `json:"publisher"`
	Tenant       string            `json:"tenant"`
	Namespace    string            `json:"namespace"`
	BundleSHA256 string            `json:"bundleSHA256"`
	Images       map[string]string `json:"images"`
	NotBefore    int64             `json:"notBefore"`
	Expires      int64             `json:"expires"`
}
type Envelope struct {
	Release   Release `json:"release"`
	Signature string  `json:"signature"`
}
type Verified struct {
	build   Build
	release Release
	bundle  Bundle
	digest  string
}

var imageID = regexp.MustCompile("^sha256:[0-9a-f]{64}$")
var scopeID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,128}$")

func (r Release) Message() ([]byte, error) {
	body, err := json.Marshal(r)
	if err != nil {
		return nil, invalid
	}
	return append([]byte(ReleaseVersion+"\n"), body...), nil
}

func (e Envelope) Encode() ([]byte, error) {
	data, err := json.Marshal(e)
	if err != nil || len(data) >= MaxSize {
		return nil, invalid
	}
	return append(data, '\n'), nil
}

func VerifyRelease(bundle, envelope []byte, pin, key, tenant, namespace string, now time.Time) (Verified, error) {
	var e Envelope
	b, err := Parse(bundle, pin)
	if err != nil || len(envelope) > MaxSize || json.Unmarshal(envelope, &e) != nil {
		return Verified{}, invalid
	}
	canonical, err := e.Encode()
	if err != nil || !bytes.Equal(envelope, canonical) {
		return Verified{}, invalid
	}
	r := e.Release
	if r.API != ReleaseVersion || r.Tenant != tenant || r.Namespace != namespace || !scopeID.MatchString(tenant) || !scopeID.MatchString(namespace) || r.BundleSHA256 != pin || now.Unix() < r.NotBefore || now.Unix() >= r.Expires || r.NotBefore <= 0 || r.Expires > 253402300799 {
		return Verified{}, invalid
	}
	msg, err := r.Message()
	if err != nil || !validSignature(key, r.Publisher, e.Signature, msg) {
		return Verified{}, invalid
	}
	used := map[string]bool{}
	for _, ed := range b.Editions {
		for _, task := range ed.Tasks {
			if !imageID.MatchString(r.Images[task.Uses]) {
				return Verified{}, invalid
			}
			used[task.Uses] = true
		}
	}
	if len(used) != len(r.Images) {
		return Verified{}, invalid
	}
	return Verified{release: r, bundle: b, digest: Pin(envelope)}, nil
}

// LoadRelease takes a bounded snapshot. Both paths are operator controlled.
func LoadRelease(file, receipt, pin, key, tenant, namespace string, now time.Time) (Verified, error) {
	b, err := readFile(file)
	if err != nil {
		return Verified{}, invalid
	}
	e, err := readFile(receipt)
	if err != nil {
		return Verified{}, invalid
	}
	return VerifyRelease(b, e, pin, key, tenant, namespace, now)
}
func (v Verified) Bundle() Bundle {
	// Return a detached copy so a caller cannot modify the verification result.
	data, _ := v.bundle.Encode()
	b, _ := Parse(data, v.release.BundleSHA256)
	return b
}

type Permit struct {
	Tenant, Namespace, Publisher, Digest string
	NotBefore, Expires                   int64
}

func (v Verified) Permit() Permit {
	r := v.release
	return Permit{r.Tenant, r.Namespace, r.Publisher, v.digest, r.NotBefore, r.Expires}
}

// The runtime identity excludes the approval window, allowing renewal of
// identical code. An image or key change always requires a new reader.
func (v Verified) Binding(uses string) (Task, string, string, error) {
	for _, ed := range v.bundle.Editions {
		for _, task := range ed.Tasks {
			if task.Uses == uses {
				task.Inputs = maps.Clone(task.Inputs)
				task.Outputs = maps.Clone(task.Outputs)
				r := v.release
				fields := []string{ReleaseVersion, r.Tenant, r.Namespace, r.Publisher, task.Digest(), r.Images[uses]}
				if v.build.API != "" {
					fields = append(fields, BuildVersion, v.build.Developer, v.build.Builder)
				}
				identity, _ := json.Marshal(fields)
				return task, r.Images[uses], Pin(identity), nil
			}
		}
	}
	return Task{}, "", "", invalid
}

func validSignature(key, fingerprint, signature string, msg []byte) bool {
	pub, err := hex.DecodeString(key)
	if err != nil || len(pub) != ed25519.PublicKeySize || hex.EncodeToString(pub) != key || Pin(pub) != fingerprint {
		return false
	}
	point, err := new(edwards25519.Point).SetBytes(pub)
	if err != nil || !bytes.Equal(point.Bytes(), pub) || new(edwards25519.Point).MultByCofactor(point).Equal(edwards25519.NewIdentityPoint()) == 1 {
		return false
	}
	sig, err := hex.DecodeString(signature)
	if err != nil || hex.EncodeToString(sig) != signature || !ed25519.Verify(pub, msg, sig) {
		return false
	}
	return true
}

func readFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, invalid
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, invalid
	}
	return io.ReadAll(io.LimitReader(f, MaxSize+1))
}
