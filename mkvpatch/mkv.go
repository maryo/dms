package mkvpatch

import (
	"bytes"
	"errors"
	"fmt"
	"io"
)

// Matroska element IDs (with their length marker bits, as written).
const (
	idEBML          = 0x1A45DFA3
	idSegment       = 0x18538067
	idCluster       = 0x1F43B675
	idTracks        = 0x1654AE6B
	idTrackEntry    = 0xAE
	idTrackNumber   = 0xD7
	idCodecID       = 0x86
	idTrackType     = 0x83
	idFlagDefault   = 0x88
	idFlagForced    = 0x55AA
	idFlagHearing   = 0x55AB
	idFlagOriginal  = 0x55AE
	idName          = 0x536E
	idLanguage      = 0x22B59C
	idLanguageBCP47 = 0x22B59D
	idVoid          = 0xEC
	idEncodings     = 0x6D80
	idEncoding      = 0x6240
	idEncodingScope = 0x5032
	idCompression   = 0x5034
	idCompAlgo      = 0x4254
	idCompSettings  = 0x4255
	idEncryption    = 0x5035
	idBlockGroup    = 0xA0
	idBlock         = 0xA1
	idCRC32         = 0xBF
)

// The furthest into a file the Tracks element is looked for: it comes
// before the clusters, after a few small elements.
const maxHeaderScan = 64 << 20

// Tracks is a file's Tracks element: where its content is and its entries.
type Tracks struct {
	// The content's offset in the file and its length (without the
	// element's ID and size).
	Offset, Length int64
	Entries        []Entry
	// The length of its size, before Offset; and of the Void element right
	// after it (muxers leave room there for changes), 0 if there is none.
	sizeLength int
	spare      int64
}

// Entry is a TrackEntry element as it is in the file.
type Entry struct {
	Raw    []byte // the whole element: ID, size and content
	Track  Track
	Number uint64
	Codec  string // CodecID, e.g. S_TEXT/UTF8
	// The bytes stripped from the start of each frame (header stripping);
	// Encoded says whether the frames are otherwise compressed or
	// encrypted.
	Stripped []byte
	Encoded  bool
}

// ErrNotMatroska is returned for files that aren't Matroska (or WebM), or
// whose Tracks element isn't found where it should be.
var ErrNotMatroska = errors.New("no Matroska Tracks element")

// ReadTracks finds and reads the Tracks element of a Matroska file.
func ReadTracks(r io.ReadSeeker) (*Tracks, error) {
	br := &posReader{r: r}
	id, size, err := br.header()
	if err != nil || id != idEBML || size < 0 {
		return nil, ErrNotMatroska
	}
	if err := br.skip(size); err != nil {
		return nil, err
	}
	if id, _, err = br.header(); err != nil || id != idSegment {
		return nil, ErrNotMatroska
	}
	for br.pos < maxHeaderScan {
		start := br.pos
		id, size, err := br.header()
		if err != nil {
			return nil, ErrNotMatroska
		}
		if id == idCluster || size < 0 {
			return nil, ErrNotMatroska
		}
		if id != idTracks {
			if err := br.skip(size); err != nil {
				return nil, ErrNotMatroska
			}
			continue
		}
		if size > 16<<20 {
			return nil, fmt.Errorf("Tracks element of %d bytes", size)
		}
		t := &Tracks{Offset: br.pos, Length: size, sizeLength: int(br.pos-start) - 4}
		content := make([]byte, size)
		if _, err := io.ReadFull(br, content); err != nil {
			return nil, err
		}
		if t.Entries, err = parseEntries(content); err != nil {
			return nil, err
		}
		at := br.pos
		if id, size, err := br.header(); err == nil && id == idVoid && size >= 0 {
			t.spare = br.pos - at + size
		}
		return t, nil
	}
	return nil, ErrNotMatroska
}

func parseEntries(content []byte) ([]Entry, error) {
	var entries []Entry
	for p := 0; p < len(content); {
		id, size, n, err := elementHeader(content[p:])
		if err != nil || size < 0 || p+n+int(size) > len(content) {
			return nil, fmt.Errorf("bad element in Tracks at %d", p)
		}
		end := p + n + int(size)
		if id == idTrackEntry {
			e := Entry{Raw: content[p:end], Track: Track{Type: "other", Language: "eng", Default: true}}
			bcp47 := ""
			for _, c := range children(content[p+n : end]) {
				switch c.id {
				case idTrackType:
					switch uintValue(c.data) {
					case 1:
						e.Track.Type = "video"
					case 2:
						e.Track.Type = "audio"
					case 0x11:
						e.Track.Type = "subtitle"
					}
				case idLanguage:
					e.Track.Language = string(bytes.TrimRight(c.data, "\x00"))
				case idLanguageBCP47:
					bcp47 = string(bytes.TrimRight(c.data, "\x00"))
				case idFlagForced:
					e.Track.Forced = uintValue(c.data) == 1
				case idFlagHearing:
					e.Track.SDH = uintValue(c.data) == 1
				case idFlagDefault:
					e.Track.Default = uintValue(c.data) == 1
				case idFlagOriginal:
					e.Track.Original = uintValue(c.data) == 1
				case idName:
					e.Track.Name = string(bytes.TrimRight(c.data, "\x00"))
				case idTrackNumber:
					e.Number = uintValue(c.data)
				case idCodecID:
					e.Codec = string(bytes.TrimRight(c.data, "\x00"))
				case idEncodings:
					e.Stripped, e.Encoded = encodings(c.data)
				}
			}
			if bcp47 != "" {
				e.Track.Language = bcp47 // it overrides Language when present
			}
			entries = append(entries, e)
		}
		// CRC-32, Void and anything else in Tracks is left out of a rewrite
		p = end
	}
	return entries, nil
}

// Rewrite is the content of a Tracks element of the same length with only
// the planned entries, in the planned order, and their default flags set as
// planned; the bytes left over are an EBML Void element.
func (t *Tracks) Rewrite(p Plan) ([]byte, error) {
	return t.rewrite(p, t.Length, true, false)
}

// Patch is what to put at the offset at to serve the file with its tracks
// as planned: the Tracks content rewritten (see Rewrite); if a flag written
// out doesn't fit, with the size of Tracks before it, taking the Void
// element after it too; if it still doesn't, the entries go without the
// elements that say only what is so by default; and at last the flags are
// set only where they are written out already (the order is as planned).
func (t *Tracks) Patch(p Plan) (at int64, b []byte, err error) {
	if b, err = t.Rewrite(p); err == nil {
		return t.Offset, b, nil
	}
	room := t.Length + t.spare
	size := make([]byte, t.sizeLength)
	if t.spare == 0 || !putSize(size, int(room)) {
		room, size = t.Length, nil
	}
	for _, how := range []struct{ add, shrink bool }{{true, false}, {true, true}, {false, false}, {false, true}} {
		if b, err = t.rewrite(p, room, how.add, how.shrink); err == nil {
			return t.Offset - int64(len(size)), append(size, b...), nil
		}
	}
	return 0, nil, err
}

// rewrite is the entries planned, room bytes with a Void element after
// them; their flags written out if add allows, the elements with default
// values left out if shrink says so.
func (t *Tracks) rewrite(p Plan, room int64, add, shrink bool) ([]byte, error) {
	var out []byte
	for _, i := range p.Keep {
		e := t.Entries[i].Raw
		if shrink {
			e = withoutDefaults(e)
		}
		switch typ := t.Entries[i].Track.Type; {
		case p.Audio && typ == "audio":
			e = withFlagDefault(e, i == p.DefaultAudio, add)
		case p.Subtitles && typ == "subtitle":
			e = withFlagDefault(e, i == p.DefaultSubtitle, add)
		}
		out = append(out, e...)
	}
	left := room - int64(len(out))
	if left == 0 {
		return out, nil
	}
	void, err := voidElement(left)
	if err != nil {
		return nil, err
	}
	return append(out, void...), nil
}

// defaultValues are the elements of a TrackEntry (their IDs) that may be
// left out when they have these values, their defaults.
var defaultValues = map[uint32][]byte{
	0xB9:     {1}, // FlagEnabled
	0x9C:     {1}, // FlagLacing
	0xAA:     {1}, // CodecDecodeAll
	0x55AA:   {0}, // FlagForced
	0x55AB:   {0}, // FlagHearingImpaired
	0x55AC:   {0}, // FlagVisualImpaired
	0x55AD:   {0}, // FlagTextDescriptions
	0x55AE:   {0}, // FlagOriginal
	0x55AF:   {0}, // FlagCommentary
	0x6DE7:   {0}, // MinCache
	0x55EE:   {0}, // MaxBlockAdditionID
	0x56AA:   {0}, // CodecDelay
	0x56BB:   {0}, // SeekPreRoll
	0x22B59C: []byte("eng"),
}

// withoutDefaults is the TrackEntry without the elements that have their
// default values.
func withoutDefaults(raw []byte) []byte {
	_, _, n, _ := elementHeader(raw)
	var content []byte
	for _, c := range children(raw[n:]) {
		if d, ok := defaultValues[c.id]; ok {
			if len(d) == 1 && len(c.data) <= 8 && uintValue(c.data) == uint64(d[0]) ||
				len(d) > 1 && bytes.Equal(bytes.TrimRight(c.data, "\x00"), d) {
				continue
			}
		}
		content = append(content, c.raw...)
	}
	return append(append(encodeID(idTrackEntry), encodeSize(int64(len(content)))...), content...)
}

// withFlagDefault is the TrackEntry with its FlagDefault set: changed where
// it is, else (it is 1 when left out) written out if 0 and add allows.
func withFlagDefault(raw []byte, on, add bool) []byte {
	var value byte
	if on {
		value = 1
	}
	_, _, n, _ := elementHeader(raw)
	at := n
	for _, c := range children(raw[n:]) {
		if c.id == idFlagDefault && len(c.data) == 1 {
			out := append([]byte(nil), raw...)
			out[at+len(c.raw)-1] = value
			return out
		}
		at += len(c.raw)
	}
	if on || !add {
		return raw
	}
	content := append(append([]byte(nil), raw[n:]...), idFlagDefault, 0x81, value)
	return append(append(encodeID(idTrackEntry), encodeSize(int64(len(content)))...), content...)
}

// encodings reads ContentEncodings: what is stripped from each frame, and
// whether the frames are encoded otherwise.
func encodings(content []byte) (stripped []byte, encoded bool) {
	for _, enc := range children(content) {
		if enc.id != idEncoding {
			continue
		}
		scope := uint64(1)
		for _, c := range children(enc.data) {
			if c.id == idEncodingScope {
				scope = uintValue(c.data)
			}
		}
		if scope&1 == 0 {
			continue // not the frames
		}
		for _, c := range children(enc.data) {
			switch c.id {
			case idEncryption:
				encoded = true
			case idCompression:
				algo, settings := uint64(0), []byte(nil)
				for _, cc := range children(c.data) {
					switch cc.id {
					case idCompAlgo:
						algo = uintValue(cc.data)
					case idCompSettings:
						settings = cc.data
					}
				}
				if algo == 3 && stripped == nil {
					stripped = settings
				} else {
					encoded = true
				}
			}
		}
	}
	return stripped, encoded
}

// voidElement is a Void element of exactly n bytes.
func voidElement(n int64) ([]byte, error) {
	switch {
	case n < 2:
		return nil, fmt.Errorf("no room for a Void element (%d bytes)", n)
	case n <= 128: // ID, 1-byte size
		return append([]byte{idVoid, 0x80 | byte(n-2)}, make([]byte, n-2)...), nil
	default: // ID, 8-byte size
		b := []byte{idVoid, 0x01, 0, 0, 0, 0, 0, 0, 0}
		size := n - 9
		for i := 8; i >= 2; i-- {
			b[i] = byte(size)
			size >>= 8
		}
		return append(b, make([]byte, n-9)...), nil
	}
}

type child struct {
	id   uint32
	data []byte // the content
	raw  []byte // the whole element
}

// children are the elements in content; it stops at anything broken.
func children(content []byte) []child {
	var ret []child
	for p := 0; p < len(content); {
		id, size, n, err := elementHeader(content[p:])
		if err != nil || size < 0 || p+n+int(size) > len(content) {
			break
		}
		end := p + n + int(size)
		ret = append(ret, child{id, content[p+n : end], content[p:end]})
		p = end
	}
	return ret
}

func uintValue(b []byte) uint64 {
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return v
}

// elementHeader reads an element's ID and size (-1 for unknown) and says
// how many bytes they take.
func elementHeader(b []byte) (id uint32, size int64, n int, err error) {
	idLen, err := vintLength(b, 4)
	if err != nil {
		return
	}
	for _, c := range b[:idLen] {
		id = id<<8 | uint32(c)
	}
	sizeLen, err := vintLength(b[idLen:], 8)
	if err != nil {
		return
	}
	s := b[idLen : idLen+sizeLen]
	v := uint64(s[0] & (0xFF >> sizeLen))
	allOnes := v == uint64(0xFF>>sizeLen)
	for _, c := range s[1:] {
		v = v<<8 | uint64(c)
		allOnes = allOnes && c == 0xFF
	}
	size = int64(v)
	if allOnes {
		size = -1
	}
	return id, size, idLen + sizeLen, nil
}

// vintLength is the length of the EBML variable-length integer starting
// b, at most max bytes; b must hold all of it.
func vintLength(b []byte, max int) (int, error) {
	if len(b) == 0 {
		return 0, io.ErrUnexpectedEOF
	}
	n, err := vintLengthOf(b[0], max)
	if err == nil && len(b) < n {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

// vintLengthOf is the length of an EBML variable-length integer by its
// first byte.
func vintLengthOf(first byte, max int) (int, error) {
	for n := 1; n <= max; n++ {
		if first&(0x80>>(n-1)) != 0 {
			return n, nil
		}
	}
	return 0, errors.New("bad EBML variable-length integer")
}

func encodeID(id uint32) []byte {
	switch {
	case id > 0xFFFFFF:
		return []byte{byte(id >> 24), byte(id >> 16), byte(id >> 8), byte(id)}
	case id > 0xFFFF:
		return []byte{byte(id >> 16), byte(id >> 8), byte(id)}
	case id > 0xFF:
		return []byte{byte(id >> 8), byte(id)}
	}
	return []byte{byte(id)}
}

// encodeSize is the shortest EBML size for n.
func encodeSize(n int64) []byte {
	for l := 1; l <= 8; l++ {
		if n < int64(1)<<(7*l)-1 { // all ones is "unknown"
			b := make([]byte, l)
			v := n
			for i := l - 1; i >= 0; i-- {
				b[i] = byte(v)
				v >>= 8
			}
			b[0] |= 0x80 >> (l - 1)
			return b
		}
	}
	panic("size too big")
}

// posReader reads EBML element headers from a stream, counting where it is.
type posReader struct {
	r   io.ReadSeeker
	pos int64
}

func (p *posReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.pos += int64(n)
	return n, err
}

func (p *posReader) skip(n int64) error {
	pos, err := p.r.Seek(n, io.SeekCurrent)
	p.pos = pos
	return err
}

func (p *posReader) header() (id uint32, size int64, err error) {
	var b [12]byte
	if _, err = io.ReadFull(p, b[:1]); err != nil {
		return
	}
	idLen, err := vintLengthOf(b[0], 4)
	if err != nil {
		return
	}
	if _, err = io.ReadFull(p, b[1:idLen]); err != nil {
		return
	}
	if _, err = io.ReadFull(p, b[idLen:idLen+1]); err != nil {
		return
	}
	sizeLen, err := vintLengthOf(b[idLen], 8)
	if err != nil {
		return
	}
	if _, err = io.ReadFull(p, b[idLen+1:idLen+sizeLen]); err != nil {
		return
	}
	id, size, _, err = elementHeader(b[:idLen+sizeLen])
	return
}
