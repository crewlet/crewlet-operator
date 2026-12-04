package boxagent

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/crewlet/crewlet-operator/internal/boxproto"
)

// A write's body follows its request line in frames: a four-byte big-endian
// length and that many bytes, ended by a frame of length zero. A body whose
// end frame never comes was cut short, and leaves the file as it was.

// WriteFrames copies body to w in frames, the end frame last, so the agent
// can tell a body that arrived whole from one cut short.
func WriteFrames(w io.Writer, body io.Reader) error {
	buf := make([]byte, 32<<10)
	var size [4]byte
	for {
		n, err := body.Read(buf)
		if n > 0 {
			binary.BigEndian.PutUint32(size[:], uint32(n)) //nolint:gosec // n is at most the buffer's 32 KiB
			if _, werr := w.Write(size[:]); werr != nil {
				return werr
			}
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
		}
		if errors.Is(err, io.EOF) {
			_, err = w.Write([]byte{0, 0, 0, 0})
			return err
		}
		if err != nil {
			return err
		}
	}
}

// errCutShort is a body whose end frame never came.
var errCutShort = errors.New("the body was cut short")

// readFrames copies frames from r to w until the end frame.
func readFrames(r *bufio.Reader, w io.Writer) error {
	var size [4]byte
	for {
		if _, err := io.ReadFull(r, size[:]); err != nil {
			return errCutShort
		}
		n := binary.BigEndian.Uint32(size[:])
		if n == 0 {
			return nil
		}
		if _, err := io.CopyN(w, r, int64(n)); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return errCutShort
			}
			return err
		}
	}
}

// kindOf is how the protocol names what a file of mode m is, "" for a
// regular file or a kind it does not name.
func kindOf(m fs.FileMode) string {
	switch {
	case m.IsDir():
		return boxproto.KindDirectory
	case m&fs.ModeSymlink != 0:
		return boxproto.KindSymlink
	case m&fs.ModeNamedPipe != 0:
		return boxproto.KindNamedPipe
	case m&fs.ModeSocket != 0:
		return boxproto.KindSocket
	case m&fs.ModeCharDevice != 0:
		return boxproto.KindCharDevice
	case m&fs.ModeDevice != 0:
		return boxproto.KindBlockDevice
	}
	return ""
}

func notRegular(p string, m fs.FileMode, onTheWay bool) *boxproto.ProblemBody {
	what := "is not a regular file"
	if onTheWay {
		what = "is on the way to the file and is not a directory"
	}
	return &boxproto.ProblemBody{Code: boxproto.CodeNotRegularFile, Message: fmt.Sprintf("%s %s", p, what),
		Kind: kindOf(m), OnTheWay: onTheWay}
}

// walk holds the way from the home to the file at local, a path under the
// home: every component on the way must be a directory, never followed as a
// link. make makes a missing one. It reports whether the way exists whole.
func (cfg *Config) walk(local string, make bool) (bool, error) {
	rel, err := filepath.Rel(cfg.Home, filepath.Dir(local))
	if err != nil || rel == "." {
		return true, err
	}
	at := cfg.Home
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		at = filepath.Join(at, part)
		info, err := os.Lstat(at)
		switch {
		case errors.Is(err, os.ErrNotExist) && make:
			if err := os.Mkdir(at, 0o750); err != nil && !errors.Is(err, os.ErrExist) {
				return false, err
			}
		case errors.Is(err, os.ErrNotExist):
			return false, nil
		case err != nil:
			return false, err
		case !info.IsDir():
			return false, notRegular(at, info.Mode(), true)
		}
	}
	return true, nil
}

func (cfg *Config) write(p string, body *bufio.Reader) (*Answer, error) {
	local, err := cfg.local(p)
	if err != nil {
		return nil, err
	}
	if local == cfg.Home {
		return nil, notRegular(p, fs.ModeDir, false)
	}
	if _, err := cfg.walk(local, true); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(local); err == nil && !info.Mode().IsRegular() {
		return nil, notRegular(p, info.Mode(), false)
	}
	staged, err := os.CreateTemp(filepath.Dir(local), "."+filepath.Base(local)+".crewlet-*")
	if err != nil {
		return nil, fmt.Errorf("staging %s: %w", p, err)
	}
	discard := func() { _ = staged.Close(); _ = os.Remove(staged.Name()) }
	if err := readFrames(body, staged); err != nil {
		discard()
		if errors.Is(err, errCutShort) {
			return &Answer{Problem: invalid(p + ": " + err.Error() + ", and the file is as it was")}, nil
		}
		return nil, fmt.Errorf("writing %s: %w", p, err)
	}
	if err := staged.Chmod(0o644); err != nil {
		discard()
		return nil, err
	}
	if err := staged.Close(); err != nil {
		_ = os.Remove(staged.Name())
		return nil, err
	}
	// The final check and the rename are one step apart: a directory put at
	// the path meanwhile makes the rename fail, never replaces it.
	if err := os.Rename(staged.Name(), local); err != nil {
		_ = os.Remove(staged.Name())
		if info, lerr := os.Lstat(local); lerr == nil && !info.Mode().IsRegular() {
			return nil, notRegular(p, info.Mode(), false)
		}
		return nil, fmt.Errorf("replacing %s: %w", p, err)
	}
	return &Answer{}, nil
}

// read opens the file at p and answers its size when opened, with the bytes
// its mode asks for to follow.
func (cfg *Config) read(p string, mode ReadMode) (*Answer, io.ReadCloser, error) {
	local, err := cfg.local(p)
	if err != nil {
		return nil, nil, err
	}
	for _, n := range []*int64{mode.Max, mode.Tail, mode.Offset, mode.Length} {
		if n != nil && *n < 0 {
			return &Answer{Problem: invalid("a read's counts are not negative")}, nil, nil
		}
	}
	if (mode.Offset == nil) != (mode.Length == nil) {
		return &Answer{Problem: invalid("a range read names both its offset and its length")}, nil, nil
	}
	whole, err := cfg.walk(local, false)
	if err != nil || !whole {
		return &Answer{}, nil, err
	}
	info, err := os.Lstat(local)
	if errors.Is(err, os.ErrNotExist) {
		return &Answer{}, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, notRegular(p, info.Mode(), false)
	}
	f, err := os.OpenFile(local, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // a path under the box's home, held to it by local and walk
	if err != nil {
		return nil, nil, fmt.Errorf("opening %s: %w", p, err)
	}
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() {
		_ = f.Close()
		if err == nil {
			err = notRegular(p, opened.Mode(), false)
		}
		return nil, nil, err
	}
	size := opened.Size()
	start, n := int64(0), size
	switch {
	case mode.Max != nil && size > *mode.Max:
		_ = f.Close()
		return &Answer{Problem: &boxproto.ProblemBody{Code: boxproto.CodeFileTooLarge,
			Message: p + " is past the read's max", Size: size}}, nil, nil
	case mode.Tail != nil:
		start = max(0, size-*mode.Tail)
		n = size - start
	case mode.Offset != nil:
		start = min(*mode.Offset, size)
		n = min(*mode.Length, size-start)
	}
	return &Answer{Size: size}, readCloser{io.NewSectionReader(f, start, n), f}, nil
}

type readCloser struct {
	io.Reader
	io.Closer
}
