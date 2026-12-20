package rollout

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"example.com/tessora/internal/native"
)

// Witness is the local rehearsal's independent epoch journal. It must live
// outside both snapshots. Competing controllers cannot reserve the same
// generation. A lost reply intentionally consumes the epoch and requires
// the operator to fence again before another activation.
type Witness struct{ Dir string }

func (w Witness) claim(pin Snapshot, epoch uint64, reverse bool) error {
	if !filepath.IsAbs(w.Dir) {
		return ErrClosed
	}
	dir, err := os.Open(w.Dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return err
	}
	prefix := native.Digest(pin.Scope)[7:] + "."
	for _, name := range names {
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		n, e := strconv.ParseUint(strings.TrimPrefix(name, prefix), 10, 64)
		if e != nil || n >= epoch {
			return ErrClosed
		}
	}
	f, err := os.OpenFile(filepath.Join(w.Dir, prefix+strconv.FormatUint(epoch, 10)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return ErrClosed
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(native.Digest([]any{pin, epoch, reverse}) + "\n")
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return dir.Sync()
}
