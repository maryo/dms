package mkvseek

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
)

func TestVoids(t *testing.T) {
	for _, n := range []uint64{2, 3, 128, 129, 130, 20000} {
		v := void(n)
		if uint64(len(v)) != n {
			t.Fatalf("void(%d) is %d bytes", n, len(v))
		}
		id, size, hl, ok := header(v, 0)
		if !ok || id != idVoid || uint64(hl)+uint64(size) != n {
			t.Fatalf("void(%d): %x %d %d", n, id, size, hl)
		}
	}
}

// simpleBlock is a SimpleBlock of the track at rel ms in its cluster.
func simpleBlock(track byte, rel int16, key bool, data string) []byte {
	flags := byte(0)
	if key {
		flags = 0x80
	}
	p := []byte{0x80 | track}
	p = binary.BigEndian.AppendUint16(p, uint16(rel))
	p = append(p, flags)
	return element(idSimpleBlock, append(p, data...))
}

// live is ffmpeg-like live Matroska: clusters of a second, video key
// frames every two seconds, audio blocks between.
func live(seconds int) []byte {
	ebml := element(idEBML, element(0x4282, []byte("matroska")))
	tracks := element(idTracks, element(0xAE, element(0xD7, []byte{1})))
	out := append(ebml, idBytes(idSegment)...)
	out = append(out, 0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF)
	out = append(out, tracks...)
	for s := 0; s < seconds; s++ {
		c := uintEl(idTimecode, uint64(s*1000), 2)
		c = append(c, simpleBlock(1, 0, s%2 == 0, "video")...)
		c = append(c, simpleBlock(2, 500, false, "audio")...)
		out = append(out, element(idCluster, c)...)
	}
	return out
}

func TestReclustered(t *testing.T) {
	src := live(9)
	ebml, tracks, ok := HeadOf(src)
	if !ok {
		t.Fatal("no head")
	}
	l := NewLayout(9, 1000) // 5 clusters of 2000 bytes
	head, err := l.Head(ebml, tracks)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(head)) != l.Base {
		t.Fatalf("head %d bytes, base %d", len(head), l.Base)
	}
	body, err := io.ReadAll(NewClusters(bytes.NewReader(src), l, 0))
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(head)+len(body)) != l.Size {
		t.Fatalf("size %d, layout %d", len(head)+len(body), l.Size)
	}
	whole := append(head, body...)
	// each slot starts with a cluster at its time (the last ones: Voids, as
	// the source ends at 9 s)
	for k := int64(0); k < l.Clusters; k++ {
		at := int(l.ClusterStart(k))
		id, _, hl, _ := header(whole, at)
		if id != idCluster {
			t.Fatalf("slot %d: %x", k, id)
		}
		_, size, thl, _ := header(whole, at+hl)
		tc := int64(0)
		for _, b := range whole[at+hl+thl : at+hl+thl+int(size)] {
			tc = tc<<8 | int64(b)
		}
		if tc != k*2000 {
			t.Fatalf("slot %d: time %d", k, tc)
		}
	}
	// the head's elements in order, the segment's size right
	_, segSize, shl, _ := header(whole, len(ebml))
	if int64(len(ebml)+shl)+segSize != l.Size {
		t.Fatalf("segment size %d", segSize)
	}
	var ids []uint32
	for i := len(ebml) + shl; i < int(l.Base); {
		id, size, hl, _ := header(whole, i)
		ids = append(ids, id)
		i += hl + int(size)
	}
	want := []uint32{idSeekHead, idInfo, idTracks, idVoid, idCues, idVoid}
	if len(ids) != len(want) {
		t.Fatalf("head %x", ids)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("head %x", ids)
		}
	}
}

func TestClusterTimesAreTheCues(t *testing.T) {
	// a subtitle from before the seek (ffmpeg gives it) first
	src := live(0)
	c := uintEl(idTimecode, 3500, 2)
	c = append(c, simpleBlock(3, 0, false, "subtitle")...)
	c = append(c, simpleBlock(1, 500, true, "video")...)
	src = append(src, element(idCluster, c)...)
	l := NewLayout(6, 1000)
	body, err := io.ReadAll(NewClusters(bytes.NewReader(src), l, 2))
	if err != nil {
		t.Fatal(err)
	}
	_, _, hl, _ := header(body, 0)
	_, size, thl, _ := header(body, hl)
	tc := int64(0)
	for _, b := range body[hl+thl : hl+thl+int(size)] {
		tc = tc<<8 | int64(b)
	}
	if tc != 4000 {
		t.Fatalf("cluster 2 at %d ms, not its Cue's 4000", tc)
	}
	// the subtitle at -500 ms in it, the video at 0
	i := hl + thl + int(size)
	for _, want := range []int16{-500, 0} {
		_, bsize, bhl, _ := header(body, i)
		if got := int16(binary.BigEndian.Uint16(body[i+bhl+1:])); got != want {
			t.Fatalf("block at %d ms, want %d", got, want)
		}
		i += bhl + int(bsize)
	}
}

func TestFromAClusterOn(t *testing.T) {
	// ffmpeg started at 4 s: its times from 4000 (output_ts_offset)
	src := live(9)
	l := NewLayout(9, 1000)
	body, err := io.ReadAll(NewClusters(bytes.NewReader(src), l, 2))
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(body)) != l.Size-l.ClusterStart(2) {
		t.Fatalf("%d bytes from cluster 2, layout %d", len(body), l.Size-l.ClusterStart(2))
	}
	if l.ClusterAt(l.ClusterStart(3)+5) != 3 || l.ClusterAt(0) != 0 {
		t.Fatal("ClusterAt")
	}
}
