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
		t := &Tracks{Offset: br.pos, Length: size}
		content := make([]byte, size)
		if _, err := io.ReadFull(br, content); err != nil {
			return nil, err
		}
		if t.Entries, err = parseEntries(content); err != nil {
			return nil, err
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
			e := Entry{Raw: content[p:end], Track: Track{Type: "other", Language: "eng"}}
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
// the planned entries, in the planned order, and the subtitles' default
// flags set as planned; the bytes left over are an EBML Void element.
func (t *Tracks) Rewrite(p Plan) ([]byte, error) {
	var out []byte
	for _, i := range p.Keep {
		e := t.Entries[i]
		if e.Track.Type != "subtitle" {
			out = append(out, e.Raw...)
			continue
		}
		var def byte
		if i == p.DefaultSubtitle {
			def = 1
		}
		out = append(out, withFlagDefault(e.Raw, def)...)
	}
	void, err := voidElement(t.Length - int64(len(out)))
	if err != nil {
		return nil, err
	}
	return append(out, void...), nil
}

// withFlagDefault is the TrackEntry with its FlagDefault set (written out:
// it is 1 when left out).
func withFlagDefault(raw []byte, value byte) []byte {
	_, _, n, _ := elementHeader(raw)
	var content []byte
	for _, c := range children(raw[n:]) {
		if c.id != idFlagDefault {
			content = append(content, c.raw...)
		}
	}
	content = append(content, idFlagDefault, 0x81, value)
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
