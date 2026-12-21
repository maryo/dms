// Package mkvseek makes Matroska streams with their index (Cues) made up
// front, for renderers that seek in a Matroska file only by its Cues and
// fetch the bytes they point at (Samsung TVs): a cluster every two seconds,
// cluster k at Base + k*Slot, each padded with an EBML Void to its slot.
// ffmpeg's output (live Matroska: small clusters, no index; key frames
// forced every two seconds) is re-clustered at its key frames; a read from
// a byte is transcoded from its cluster's time.
//
// The stream's size and the clusters' places follow from its duration and
// rate alone (the head has room kept for ffmpeg's header), so a listing can
// give its size before anything is transcoded.
package mkvseek

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// ClusterSeconds is the time of a cluster.
const ClusterSeconds = 2

// headReserve is the room for ffmpeg's EBML header and Tracks, and the
// SeekHead and Info, before the Cues.
const headReserve = 64 << 10

const (
	idEBML        = 0x1A45DFA3
	idSegment     = 0x18538067
	idSeekHead    = 0x114D9B74
	idInfo        = 0x1549A966
	idTracks      = 0x1654AE6B
	idCues        = 0x1C53BB6B
	idCluster     = 0x1F43B675
	idTimecode    = 0xE7
	idSimpleBlock = 0xA3
	idBlockGroup  = 0xA0
	idBlock       = 0xA1
	idVoid        = 0xEC
)

func idBytes(id uint32) []byte {
	b := binary.BigEndian.AppendUint32(nil, id)
	for len(b) > 1 && b[0] == 0 {
		b = b[1:]
	}
	return b
}

// sizeVint is v as an EBML size of n bytes (the shortest when n is 0).
func sizeVint(v uint64, n int) []byte {
	if n == 0 {
		n = 1
		for n < 8 && v >= 1<<(7*n)-1 {
			n++
		}
	}
	x := v | 1<<(7*n)
	return binary.BigEndian.AppendUint64(nil, x)[8-n:]
}

func element(id uint32, payload []byte) []byte {
	b := append(idBytes(id), sizeVint(uint64(len(payload)), 0)...)
	return append(b, payload...)
}

func uintEl(id uint32, v uint64, n int) []byte {
	return element(id, binary.BigEndian.AppendUint64(nil, v)[8-n:])
}

// void is an EBML Void of exactly total bytes (at least 2).
func void(total uint64) []byte {
	for n := 1; n <= 8; n++ {
		if total < uint64(1+n) {
			break
		}
		data := total - 1 - uint64(n)
		if data < 1<<(7*n)-1 {
			b := append([]byte{idVoid}, sizeVint(data, n)...)
			return append(b, make([]byte, data)...)
		}
	}
	panic(fmt.Sprintf("mkvseek: no Void of %d bytes", total))
}

func vintLen(b byte) int {
	for n := 1; n <= 8; n++ {
		if b&(0x80>>(n-1)) != 0 {
			return n
		}
	}
	return 9
}

// header reads an element's id and size at d[i:]: the size is -1 when
// unknown; ok is false when d hasn't all of the header.
func header(d []byte, i int) (id uint32, size int64, hl int, ok bool) {
	if i >= len(d) {
		return
	}
	il := vintLen(d[i])
	if il > 4 || len(d) < i+il+1 {
		return
	}
	for _, b := range d[i : i+il] {
		id = id<<8 | uint32(b)
	}
	sl := vintLen(d[i+il])
	if sl > 8 || len(d) < i+il+sl {
		return
	}
	v := uint64(d[i+il]) & (0xFF >> sl)
	for k := 1; k < sl; k++ {
		v = v<<8 | uint64(d[i+il+k])
	}
	size = int64(v)
	if v == 1<<(7*sl)-1 {
		size = -1
	}
	return id, size, il + sl, true
}

// Layout is where a stream's parts are.
type Layout struct {
	Duration float64 // seconds
	Clusters int64
	Slot     int64 // the bytes of a cluster's slot
	Base     int64 // the first cluster's offset
	Size     int64
}

// NewLayout lays out a stream of duration seconds at rate bytes a second.
func NewLayout(duration float64, rate int64) Layout {
	clusters := max(int64(math.Ceil(duration/ClusterSeconds)), 1)
	l := Layout{Duration: duration, Clusters: clusters, Slot: rate * ClusterSeconds}
	l.Base = headReserve + int64(len(l.cues(0))) + 16
	l.Size = l.Base + clusters*l.Slot
	return l
}

// cues are the Cues, the clusters' positions in the segment from first;
// fixed-size entries, so that their size doesn't depend on the positions.
func (l Layout) cues(first int64) []byte {
	var p []byte
	for k := int64(0); k < l.Clusters; k++ {
		tp := append(uintEl(0xF7, 1, 1), uintEl(0xF1, uint64(first+k*l.Slot), 8)...) // CueTrack: the video, CueClusterPosition
		cp := append(uintEl(0xB3, uint64(k*ClusterSeconds*1000), 8), element(0xB7, tp)...)
		p = append(p, element(0xBB, cp)...)
	}
	return element(idCues, p)
}

// ClusterAt is the cluster a byte offset is in (the head counts as cluster
// 0's).
func (l Layout) ClusterAt(offset int64) int64 {
	if offset < l.Base {
		return 0
	}
	return min((offset-l.Base)/l.Slot, l.Clusters-1)
}

// ClusterStart is cluster k's offset.
func (l Layout) ClusterStart(k int64) int64 { return l.Base + k*l.Slot }

// Head is the stream up to its first cluster: ffmpeg's EBML header and
// Tracks (see Probe), a SeekHead, an Info with the duration and a time
// scale of 1 ms (TVs take subtitle times only so), the Cues, a Void.
func (l Layout) Head(ebml, tracks []byte) ([]byte, error) {
	info := uintEl(0x2AD7B1, 1_000_000, 4)
	info = append(info, element(0x4489, binary.BigEndian.AppendUint64(nil, math.Float64bits(l.Duration*1000)))...)
	info = append(info, element(0x4D80, []byte("dms"))...)
	info = element(idInfo, append(info, element(0x5741, []byte("dms"))...))
	seekHead := func(infoPos, tracksPos, cuesPos int64) []byte {
		var p []byte
		for _, e := range []struct {
			id  uint32
			pos int64
		}{{idInfo, infoPos}, {idTracks, tracksPos}, {idCues, cuesPos}} {
			s := append(element(0x53AB, idBytes(e.id)), uintEl(0x53AC, uint64(e.pos), 8)...)
			p = append(p, element(0x4DBB, s)...)
		}
		return element(idSeekHead, p)
	}
	segmentData := int64(len(ebml)) + 4 + 8
	infoPos := int64(len(seekHead(0, 0, 0)))
	tracksPos := infoPos + int64(len(info))
	cuesPos := tracksPos + int64(len(tracks))
	if segmentData+cuesPos > headReserve {
		return nil, fmt.Errorf("mkvseek: ffmpeg's header is %d bytes, over %d", segmentData+cuesPos, headReserve)
	}
	// the Cues right after the reserve, as NewLayout reckoned
	cuesPos = headReserve - segmentData
	head := append([]byte{}, ebml...)
	head = append(head, idBytes(idSegment)...)
	head = append(head, sizeVint(uint64(l.Size-segmentData), 8)...)
	head = append(head, seekHead(infoPos, tracksPos, cuesPos)...)
	head = append(head, info...)
	head = append(head, tracks...)
	if gap := headReserve - int64(len(head)); gap > 0 {
		if gap == 1 {
			return nil, errors.New("mkvseek: a 1-byte gap in the head")
		}
		head = append(head, void(uint64(gap))...)
	}
	head = append(head, l.cues(l.Base-segmentData)...)
	head = append(head, void(uint64(l.Base-int64(len(head))))...)
	return head, nil
}

// HeadOf finds ffmpeg's EBML header and Tracks at the start of its output;
// ok is false while it has not all of them.
func HeadOf(out []byte) (ebml, tracks []byte, ok bool) {
	id, size, hl, ok := header(out, 0)
	if !ok || id != idEBML || size < 0 || len(out) < hl+int(size) {
		return nil, nil, false
	}
	end := hl + int(size)
	ebml = out[:end]
	id, _, shl, ok := header(out, end)
	if !ok || id != idSegment {
		return nil, nil, false
	}
	for i := end + shl; ; {
		id, size, hl, ok := header(out, i)
		if !ok || size < 0 || len(out) < i+hl+int(size) {
			return nil, nil, false
		}
		if id == idTracks {
			return ebml, out[i : i+hl+int(size)], true
		}
		if id == idCluster {
			return nil, nil, false
		}
		i += hl + int(size)
	}
}

// Probe reads ffmpeg's header from its output.
func Probe(out io.Reader) (ebml, tracks []byte, err error) {
	var buf []byte
	chunk := make([]byte, 64<<10)
	for {
		if e, t, ok := HeadOf(buf); ok {
			return bytes.Clone(e), bytes.Clone(t), nil
		}
		n, err := out.Read(chunk)
		buf = append(buf, chunk[:n]...)
		if err != nil || len(buf) > 16<<20 {
			return nil, nil, errors.New("mkvseek: no Matroska header from ffmpeg")
		}
	}
}

type block struct {
	time  int64
	key   bool
	bytes []byte
	relAt int
}

// Clusters re-clusters ffmpeg's live Matroska, from cluster First: clusters
// starting at the video's key frames at or past each cluster's time, each
// padded to its slot, then Voids to the stream's end.
type Clusters struct {
	src    io.Reader
	layout Layout
	buf    []byte
	pos    int
	inSeg  bool
	// the cluster being parsed: its end in buf (-1: none), its time
	clusterEnd  int
	clusterTime int64
	// the cluster being made
	making      bool
	k           int64
	makingTime  int64
	makingBytes []byte
	next        int64
	ready       []byte
	done        bool
	// Overflows counts clusters over their slot (their place after is off).
	Overflows int
}

// NewClusters reads ffmpeg's output from cluster first's time.
func NewClusters(src io.Reader, layout Layout, first int64) *Clusters {
	return &Clusters{src: src, layout: layout, clusterEnd: -1, next: first}
}

func (c *Clusters) emit() {
	if !c.making {
		return
	}
	c.making = false
	build := func(tcLen int) []byte {
		p := append(uintEl(idTimecode, uint64(max(c.makingTime, 0)), tcLen), c.makingBytes...)
		b := append(idBytes(idCluster), sizeVint(uint64(len(p)), 8)...)
		return append(b, p...)
	}
	room := c.layout.Slot
	cl := build(8)
	if room-int64(len(cl)) == 1 {
		cl = build(7) // a Void can't be 1 byte
	}
	c.ready = append(c.ready, cl...)
	switch n := int64(len(cl)); {
	case n > room:
		c.Overflows++
	case n < room:
		c.ready = append(c.ready, void(uint64(room-n))...)
	}
	c.next = c.k + 1
}

func (c *Clusters) add(b block) {
	boundary := func(k int64) int64 { return k * ClusterSeconds * 1000 }
	if !c.making || (b.key && b.time >= boundary(c.k+1)-500) {
		k := c.next
		if c.making {
			k = c.k + 1
		}
		c.emit()
		if k >= c.layout.Clusters {
			return
		}
		// the cluster's time its Cue's: blocks before it (subtitles ffmpeg
		// gives from before a seek, a key frame a little early) at negative
		// times in it
		c.making, c.k, c.makingTime, c.makingBytes = true, k, boundary(k), nil
	}
	rel := b.time - c.makingTime
	if rel < math.MinInt16 || rel > math.MaxInt16 {
		return // too far from the cluster's time to be in it
	}
	bs := b.bytes
	binary.BigEndian.PutUint16(bs[b.relAt:], uint16(int16(rel)))
	c.makingBytes = append(c.makingBytes, bs...)
}

// parse takes the blocks of what is read so far.
func (c *Clusters) parse() error {
	for {
		if !c.inSeg {
			id, size, hl, ok := header(c.buf, c.pos)
			if !ok {
				return nil
			}
			switch id {
			case idEBML:
				if size < 0 || len(c.buf) < c.pos+hl+int(size) {
					return nil
				}
				c.pos += hl + int(size)
			case idSegment:
				c.pos += hl
				c.inSeg = true
			default:
				return errors.New("mkvseek: not Matroska from ffmpeg")
			}
			continue
		}
		if c.clusterEnd >= 0 {
			if c.pos >= c.clusterEnd {
				c.clusterEnd = -1
				continue
			}
			id, size, hl, ok := header(c.buf, c.pos)
			if !ok {
				return nil
			}
			if size < 0 {
				return errors.New("mkvseek: a block of unknown size")
			}
			end := c.pos + hl + int(size)
			if len(c.buf) < end {
				return nil
			}
			switch id {
			case idTimecode:
				var t int64
				for _, b := range c.buf[c.pos+hl : end] {
					t = t<<8 | int64(b)
				}
				c.clusterTime = t
			case idSimpleBlock, idBlockGroup:
				start := -1
				if id == idSimpleBlock {
					start = c.pos + hl
				} else {
					for z := c.pos + hl; z < end; {
						zid, zsize, zhl, ok := header(c.buf, z)
						if !ok || zsize < 0 {
							return errors.New("mkvseek: a bad block group")
						}
						if zid == idBlock {
							start = z + zhl
							break
						}
						z += zhl + int(zsize)
					}
				}
				if start >= 0 {
					tl := vintLen(c.buf[start])
					track := uint64(c.buf[start]) & (0xFF >> tl)
					rel := int64(int16(binary.BigEndian.Uint16(c.buf[start+tl:])))
					flags := c.buf[start+tl+2]
					c.add(block{
						time:  c.clusterTime + rel,
						key:   track == 1 && id == idSimpleBlock && flags&0x80 != 0,
						bytes: bytes.Clone(c.buf[c.pos:end]),
						relAt: start + tl - c.pos,
					})
				}
			}
			c.pos = end
			continue
		}
		id, size, hl, ok := header(c.buf, c.pos)
		if !ok {
			return nil
		}
		if size < 0 {
			return errors.New("mkvseek: an element of unknown size")
		}
		if id == idCluster {
			c.clusterEnd = c.pos + hl + int(size)
			c.clusterTime = 0
			c.pos += hl
			continue
		}
		if len(c.buf) < c.pos+hl+int(size) {
			return nil
		}
		c.pos += hl + int(size)
	}
}

func (c *Clusters) Read(p []byte) (int, error) {
	for len(c.ready) == 0 {
		if c.done {
			return 0, io.EOF
		}
		chunk := make([]byte, 64<<10)
		n, err := c.src.Read(chunk)
		c.buf = append(c.buf, chunk[:n]...)
		if perr := c.parse(); perr != nil {
			return 0, perr
		}
		if c.pos > 1<<20 {
			c.buf = c.buf[c.pos:]
			if c.clusterEnd >= 0 {
				c.clusterEnd -= c.pos
			}
			c.pos = 0
		}
		if err != nil {
			// ffmpeg's end: the last cluster, then the slots left as Voids
			c.emit()
			for ; c.next < c.layout.Clusters; c.next++ {
				c.ready = append(c.ready, void(uint64(c.layout.Slot))...)
			}
			c.done = true
		}
	}
	n := copy(p, c.ready)
	c.ready = c.ready[n:]
	return n, nil
}
