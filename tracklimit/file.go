package tracklimit

import (
	"errors"
	"io"
)

// File is a file read with a part of it replaced by bytes of the same
// length: a Matroska file with its Tracks element rewritten.
type File struct {
	r     io.ReadSeeker
	at    int64 // where the replacement starts
	patch []byte
	pos   int64
}

// NewFile reads r with patch in place of the len(patch) bytes from at.
func NewFile(r io.ReadSeeker, at int64, patch []byte) *File {
	return &File{r: r, at: at, patch: patch}
}

// Patched reads the file with its Tracks element as planned; ok is false
// when it needs no change (or it isn't a Matroska file we can change).
func Patched(r io.ReadSeeker, rules Rules) (f *File, ok bool, err error) {
	t, err := ReadTracks(r)
	if err != nil {
		if errors.Is(err, ErrNotMatroska) {
			err = nil
		}
		return nil, false, err
	}
	tracks := make([]Track, len(t.Entries))
	for i, e := range t.Entries {
		tracks[i] = e.Track
	}
	plan, needed := MakePlan(tracks, rules)
	if !needed {
		return nil, false, nil
	}
	content, err := t.Rewrite(plan)
	if err != nil {
		return nil, false, err
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, false, err
	}
	return NewFile(r, t.Offset, content), true, nil
}

func (f *File) Read(b []byte) (int, error) {
	end := f.at + int64(len(f.patch))
	if f.pos >= f.at && f.pos < end {
		n := copy(b, f.patch[f.pos-f.at:])
		f.pos += int64(n)
		return n, nil
	}
	if f.pos < f.at && f.pos+int64(len(b)) > f.at {
		b = b[:f.at-f.pos] // up to the replacement
	}
	if _, err := f.r.Seek(f.pos, io.SeekStart); err != nil {
		return 0, err
	}
	n, err := f.r.Read(b)
	f.pos += int64(n)
	return n, err
}

func (f *File) Seek(offset int64, whence int) (int64, error) {
	var base int64
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		base = f.pos
	case io.SeekEnd:
		end, err := f.r.Seek(0, io.SeekEnd)
		if err != nil {
			return 0, err
		}
		base = end
	default:
		return 0, errors.New("bad whence")
	}
	if base+offset < 0 {
		return 0, errors.New("negative position")
	}
	f.pos = base + offset
	return f.pos, nil
}
