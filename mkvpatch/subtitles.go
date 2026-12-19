package mkvpatch

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"unicode/utf8"

	"github.com/anacrolix/dms/srt"
)

// A text subtitle block is found by what is to change in its text (markup
// as srt.Plain takes it out, line breaks), then its header before it: a
// Block of a text track in a BlockGroup, not laced, whose frame holds the
// mark (see frameAt). The block is changed in place, so that the file keeps its size:
// its frame changed, the block that much shorter and an EBML
// Void element after it, in the room left. If there is too little room for
// one (a byte), the lines are padded with spaces instead, on both sides,
// so that they stay centred. Anything that doesn't fit is left as it is:
// then the renderer shows the markup, as without this.

// maxFrame is the longest subtitle frame changed; it is also as far before
// a mark as its block's header is looked for. maxGroupRest is the most of
// its BlockGroup after the block (BlockDuration and the like). Each chunk
// is read with that much around it, and more, to see the whole group.
const (
	maxFrame     = 4096
	maxGroupRest = 256
	margin       = maxFrame + maxGroupRest + 64
)

// chunk is how much is read and changed at once.
var chunk int64 = 256 << 10

// textTrack is a text subtitle track's way of storing its frames.
type textTrack struct {
	ass      bool   // S_TEXT/ASS, S_TEXT/SSA: fields before the text
	stripped []byte // header stripping: the start of each frame
}

// textTracks are the file's text subtitle tracks that can be changed, by
// their numbers.
func textTracks(t *Tracks) map[uint64]textTrack {
	m := map[uint64]textTrack{}
	for _, e := range t.Entries {
		if e.Track.Type != "subtitle" || e.Encoded || e.Number == 0 {
			continue
		}
		switch e.Codec {
		case "S_TEXT/UTF8":
			m[e.Number] = textTrack{stripped: e.Stripped}
		case "S_TEXT/ASS", "S_TEXT/SSA":
			m[e.Number] = textTrack{ass: true, stripped: e.Stripped}
		}
	}
	return m
}

// Subtitles reads a Matroska file with its text subtitles changed: without
// markup, with other line breaks.
type Subtitles struct {
	r      io.ReadSeeker
	tracks map[uint64]textTrack
	plain  bool
	eol    []byte // the line break; nil as they are
	// Text tracks left out of the Tracks element (see Plan), whose blocks
	// are hidden: players may skip the rest of a cluster at a block of a
	// track they don't know.
	hidden map[uint64]bool
	size   int64
	pos    int64
	at     int64  // where buf is in the file
	buf    []byte // read and changed
}

func newSubtitles(r io.ReadSeeker, t *Tracks, plain bool, eol []byte, left []uint64) (*Subtitles, bool, error) {
	tracks := textTracks(t)
	hidden := map[uint64]bool{}
	for _, n := range left {
		if _, ok := tracks[n]; ok {
			hidden[n] = true
		}
	}
	if len(tracks) == 0 || !plain && eol == nil && len(hidden) == 0 {
		return nil, false, nil
	}
	size, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, false, err
	}
	return &Subtitles{r: r, tracks: tracks, plain: plain, eol: eol, hidden: hidden, size: size}, true, nil
}

func (p *Subtitles) Read(b []byte) (int, error) {
	if p.pos >= p.size {
		return 0, io.EOF
	}
	if p.pos < p.at || p.pos >= p.at+int64(len(p.buf)) {
		if err := p.load(p.pos); err != nil {
			return 0, err
		}
	}
	n := copy(b, p.buf[p.pos-p.at:])
	p.pos += int64(n)
	return n, nil
}

// load reads a chunk from start, with enough around it to see whole
// blocks, and changes it.
func (p *Subtitles) load(start int64) error {
	end := min(start+chunk, p.size)
	from := max(start-margin, 0)
	to := min(end+margin, p.size)
	window := make([]byte, to-from)
	if _, err := p.r.Seek(from, io.SeekStart); err != nil {
		return err
	}
	if _, err := io.ReadFull(p.r, window); err != nil {
		return err
	}
	p.change(window)
	p.at, p.buf = start, window[start-from:end-from]
	return nil
}

// mark says whether b[i:] starts with what may change: markup ("{\", or
// "<" and what tags start with), a line break (ASS's "\N").
func (p *Subtitles) mark(b []byte, i int) bool {
	if i+1 >= len(b) {
		return false
	}
	switch next := b[i+1]; b[i] {
	case '{':
		return p.plain && next == '\\'
	case '<':
		return p.plain && (next == '/' || bytes.IndexByte([]byte("ibusfrcvlIBUSFRCVL0123456789"), next) >= 0)
	case '\r', '\n':
		return p.eol != nil
	case '\\':
		return p.eol != nil && next == 'N'
	}
	return false
}

// change changes the text subtitle frames in b.
func (p *Subtitles) change(b []byte) {
	p.hide(b)
	if !p.plain && p.eol == nil {
		return
	}
	done := 0 // changed up to here
	for {
		i := bytes.IndexAny(b[done:], "{<\r\n\\")
		if i < 0 {
			return
		}
		m := done + i
		if !p.mark(b, m) {
			done = m + 1
			continue
		}
		h, n, start, end, track, ok := p.frameAt(b, m)
		if !ok {
			done = m + 1
			continue
		}
		frame := append(append([]byte(nil), track.stripped...), b[start:end]...)
		plain := p.frame(frame, track.ass, shorter)
		// the stripped start can't change
		if k := len(frame) - len(plain); plain != nil && k >= 2 && voids && bytes.HasPrefix(plain, track.stripped) {
			void, err := voidElement(int64(k))
			if err == nil && putSize(b[h+1:h+n], end-k-(h+n)) {
				copy(b[start:], plain[len(track.stripped):])
				copy(b[end-k:end], void)
				done = end
				continue
			}
		}
		plain = p.frame(frame, track.ass, centred)
		if !bytes.HasPrefix(plain, track.stripped) {
			plain = p.frame(frame, track.ass, padded)
		}
		if plain != nil && bytes.HasPrefix(plain, track.stripped) {
			copy(b[start:end], plain[len(track.stripped):])
		}
		done = end
	}
}

// hide makes the BlockGroups of hidden tracks in b Void elements: one
// byte, their ID, changed.
func (p *Subtitles) hide(b []byte) {
	if len(p.hidden) == 0 {
		return
	}
	for g := 0; ; g++ {
		i := bytes.IndexByte(b[g:], idBlockGroup)
		if i < 0 {
			return
		}
		g += i
		_, _, _, groupEnd, number, ok := p.block(b, g+1+vintLen(b, g+1))
		if !ok || !p.hidden[number] {
			continue
		}
		b[g] = idVoid
		g = groupEnd - 1
	}
}

// vintLen is the length of the EBML size at b[i:]; 0 if there is none.
func vintLen(b []byte, i int) int {
	if i >= len(b) {
		return 0
	}
	n, err := vintLength(b[i:], 8)
	if err != nil {
		return 0
	}
	return n
}

// block reads the text subtitle block at b[h:] (see frameAt): the length
// of its ID and size, its frame's bounds and its track's number.
func (p *Subtitles) block(b []byte, h int) (n, start, end, groupEnd int, number uint64, ok bool) {
	if h >= len(b) || b[h] != idBlock {
		return
	}
	_, size, n, err := elementHeader(b[h:])
	if err != nil || size < 4 || h+n >= len(b) {
		return
	}
	tn, err := vintLength(b[h+n:], 8)
	if err != nil {
		return
	}
	number = uint64(b[h+n] & (0xFF >> tn))
	for _, c := range b[h+n+1 : h+n+tn] {
		number = number<<8 | uint64(c)
	}
	t, known := p.tracks[number]
	start = h + n + tn + 3 // timecode, flags
	end = h + n + int(size)
	if !known || end > len(b) || start > end || end-start > maxFrame || b[start-1]&0x06 != 0 {
		return
	}
	groupEnd, inside := inGroup(b, h, end)
	if !inside || !isText(append(append([]byte(nil), t.stripped...), b[start:end]...)) {
		return
	}
	return n, start, end, groupEnd, number, true
}

// frameAt finds the block whose frame holds b[m:m+2]: where it starts in
// b, the length of its ID and size, its frame's bounds and its track. It
// takes only a Block in a BlockGroup (text subtitles are stored so, for
// their durations) that is all there, the group's other elements after it
// to its end, and a frame of text: random bytes of a video hardly ever look
// so.
func (p *Subtitles) frameAt(b []byte, m int) (h, n, start, end int, track textTrack, ok bool) {
	for h = m - 1; h >= 0 && h >= m-maxFrame-24; h-- {
		n, start, end, _, number, found := p.block(b, h)
		if found && start <= m && m+2 <= end {
			return h, n, start, end, p.tracks[number], true
		}
	}
	return 0, 0, 0, 0, textTrack{}, false
}

// inGroup says whether the block from h to end is the first element of a
// BlockGroup, followed by whole elements to the group's end, all in b.
func inGroup(b []byte, h, end int) (groupEnd int, ok bool) {
	for l := 1; l <= 8; l++ {
		g := h - 1 - l
		if g < 0 || b[g] != idBlockGroup {
			continue
		}
		_, size, n, err := elementHeader(b[g:])
		if err != nil || n != 1+l || size < 0 {
			continue
		}
		gend := h + int(size)
		if gend < end || gend > len(b) || gend-end > maxGroupRest {
			continue
		}
		for e := end; e <= gend; {
			if e == gend {
				return gend, true
			}
			_, size, n, err := elementHeader(b[e:gend])
			if err != nil || size < 0 || e+n+int(size) > gend {
				break
			}
			e += n + int(size)
		}
	}
	return 0, false
}

// isText says whether the frame is UTF-8 text, without control characters
// but line ends and tabs, and NULs at its end (as some muxers write).
func isText(frame []byte) bool {
	frame = bytes.TrimRight(frame, "\x00")
	if !utf8.Valid(frame) {
		return false
	}
	for _, c := range frame {
		if c < 0x20 && c != '\r' && c != '\n' && c != '\t' || c == 0x7F {
			return false
		}
	}
	return true
}

// putSize writes the EBML size v over the size in b, in as many bytes;
// false if it doesn't fit.
func putSize(b []byte, v int) bool {
	l := len(b)
	if l == 0 || l > 8 || v < 0 || uint64(v) >= uint64(1)<<(7*l)-1 {
		return false
	}
	for i := l - 1; i >= 0; i-- {
		b[i] = byte(v)
		v >>= 8
	}
	b[0] |= 0x80 >> (l - 1)
	return true
}

var assOverride = regexp.MustCompile(`\{[^{}]*\}`) // and comments

// How plainFrame makes up for the markup taken out.
const (
	shorter = iota // not: the frame is shorter
	centred        // spaces on both sides of the lines
	padded         // spaces after the lines
)

// voids says whether blocks are made shorter, with Void elements after
// them; else their lines are padded.
var voids = true

// frame is the subtitle frame changed, made up for as fill says; nil if
// nothing changes. ASS frames keep the fields before their text, and lose
// only their override blocks ({\an8}, {\i1}) and comments; their line
// breaks (\N) are changed as srt's are, their hard spaces (\h) kept.
func (p *Subtitles) frame(frame []byte, ass bool, fill int) []byte {
	head, text := []byte(nil), frame
	if ass {
		// ReadOrder, Layer, Style, Name, MarginL, MarginR, MarginV, Effect,
		// Text
		i := 0
		for n := 0; n < 8; n++ {
			j := bytes.IndexByte(frame[i:], ',')
			if j < 0 {
				return nil
			}
			i += j + 1
		}
		head, text = frame[:i], frame[i:]
	}
	var out []byte
	for _, line := range lines(text, ass) {
		body, eol := line[0], line[1]
		plain := body
		if p.plain {
			plain = srt.Plain(body)
			if ass {
				plain = assOverride.ReplaceAll(body, nil)
			}
		}
		if p.eol != nil && len(eol) > 0 {
			eol = p.eol
		}
		pad, left := len(line[0])+len(line[1])-len(plain)-len(eol), 0
		if pad < 0 {
			return nil // no room
		}
		switch fill {
		case shorter:
			pad = 0
		case centred:
			left = pad / 2
		}
		out = append(out, bytes.Repeat([]byte(" "), left)...)
		out = append(out, plain...)
		out = append(out, bytes.Repeat([]byte(" "), pad-left)...)
		out = append(out, eol...)
	}
	out = append(append([]byte(nil), head...), out...)
	if bytes.Equal(out, frame) || fill != shorter && len(out) != len(frame) {
		return nil
	}
	return out
}

// lines are the text's lines and their line breaks: srt's "\r\n", "\n"
// or "\r"; ASS's "\N".
func lines(text []byte, ass bool) [][2][]byte {
	var ret [][2][]byte
	for len(text) > 0 {
		var i, n int
		if ass {
			if i = bytes.Index(text, []byte(`\N`)); i >= 0 {
				n = 2
			}
		} else if i = bytes.IndexAny(text, "\r\n"); i >= 0 {
			n = 1
			if text[i] == '\r' && i+1 < len(text) && text[i+1] == '\n' {
				n = 2
			}
		}
		if i < 0 {
			i = len(text)
		}
		ret = append(ret, [2][]byte{text[:i], text[i : i+n]})
		text = text[i+n:]
	}
	return ret
}

func (p *Subtitles) Seek(offset int64, whence int) (int64, error) {
	var base int64
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		base = p.pos
	case io.SeekEnd:
		base = p.size
	default:
		return 0, errors.New("bad whence")
	}
	if base+offset < 0 {
		return 0, errors.New("negative position")
	}
	p.pos = base + offset
	return p.pos, nil
}
