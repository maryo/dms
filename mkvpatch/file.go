package mkvpatch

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

// Options say how files are changed.
type Options struct {
	Rules
	// Text subtitles without markup, for renderers that show it as text.
	PlainText bool
	// The line break of srt subtitles, for renderers that take only that
	// one ("\r"); nil to keep them as they are.
	LineBreak []byte
}

// Open reads the file changed as the options say; ok is false when it
// needs no change (or it isn't a Matroska file we can change).
func Open(r io.ReadSeeker, o Options) (f io.ReadSeeker, ok bool, err error) {
	t, err := ReadTracks(r)
	if err != nil {
		if errors.Is(err, ErrNotMatroska) {
			err = nil
		}
		return nil, false, err
	}
	f = r
	tracks := make([]Track, len(t.Entries))
	for i, e := range t.Entries {
		tracks[i] = e.Track
	}
	var left []uint64
	plan, needed := MakePlan(tracks, o.Rules)
	var content []byte
	var at int64
	if needed {
		at, content, err = t.Patch(plan)
		// only the order and default flags: no room for them is no error,
		// the file is as good as it is
		if err != nil && o.Rules.MaxTracks > 0 && len(tracks) > o.Rules.MaxTracks {
			return nil, false, err
		}
	}
	if content != nil {
		f, ok = NewFile(r, at, content), true
		kept := map[int]bool{}
		for _, i := range plan.Keep {
			kept[i] = true
		}
		for i, e := range t.Entries {
			if !kept[i] {
				left = append(left, e.Number)
			}
		}
	}
	// the blocks are after the Tracks element: the rewrite doesn't reach
	// them
	s, changed, err := newSubtitles(f, t, o.PlainText, o.LineBreak, left)
	if err != nil {
		return nil, false, err
	}
	if changed {
		f, ok = s, true
	}
	if !ok {
		return nil, false, nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, false, err
	}
	return f, true, nil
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
