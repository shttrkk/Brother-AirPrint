package main

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

func syntheticURF(width, height uint32, rows [][]byte) []byte {
	var b bytes.Buffer
	b.WriteString("UNIRAST\x00")
	binary.Write(&b, binary.BigEndian, uint32(1))
	h := make([]byte, 32)
	h[0], h[1] = 8, 0
	binary.BigEndian.PutUint32(h[12:16], width)
	binary.BigEndian.PutUint32(h[16:20], height)
	binary.BigEndian.PutUint32(h[20:24], 600)
	b.Write(h)
	for _, row := range rows {
		b.WriteByte(0)
		b.WriteByte(byte(257 - len(row)))
		b.Write(row)
	}
	return b.Bytes()
}

func TestConvertAppleRasterToOneBitCUPSRaster(t *testing.T) {
	in := syntheticURF(8, 2, [][]byte{{0, 255, 0, 255, 0, 255, 0, 255}, {255, 255, 255, 255, 255, 255, 255, 255}})
	var out bytes.Buffer
	if err := convert(bytes.NewReader(in), &out, 2, "PageSize=Tiny sides=two-sided-long-edge"); err != nil {
		t.Fatal(err)
	}
	data := out.Bytes()
	if string(data[:4]) != "3SaR" || len(data) != 4+cupsHeader2Size+2 {
		t.Fatalf("bad CUPS raster: magic=%q size=%d", data[:4], len(data))
	}
	h := data[4 : 4+cupsHeader2Size]
	if got := binary.LittleEndian.Uint32(h[272:276]); got != 1 {
		t.Fatalf("Duplex=%d", got)
	}
	if got := binary.LittleEndian.Uint32(h[340:344]); got != 2 {
		t.Fatalf("NumCopies=%d", got)
	}
	if got := binary.LittleEndian.Uint32(h[384:388]); got != 1 {
		t.Fatalf("cupsBitsPerColor=%d", got)
	}
	if got := binary.LittleEndian.Uint32(h[392:396]); got != 1 {
		t.Fatalf("cupsBytesPerLine=%d", got)
	}
	if got := math.Float32frombits(binary.LittleEndian.Uint32(h[424:428])); got != 1 {
		t.Fatalf("cupsBorderlessScalingFactor=%g", got)
	}
	if got := math.Float32frombits(binary.LittleEndian.Uint32(h[428:432])); got <= 0 {
		t.Fatalf("cupsPageSize[0]=%g", got)
	}
	if string(bytes.TrimRight(h[1732:1796], "\x00")) != "Tiny" {
		t.Fatalf("PageSizeName=%q", h[1732:1796])
	}
	if data[len(data)-1] != 0 {
		t.Fatalf("white row became %#x", data[len(data)-1])
	}
}

func TestRepeatRowsAndClearToWhite(t *testing.T) {
	var in bytes.Buffer
	in.WriteString("UNIRAST\x00")
	binary.Write(&in, binary.BigEndian, uint32(1))
	h := make([]byte, 32)
	h[0], h[1] = 8, 0
	binary.BigEndian.PutUint32(h[12:16], 8)
	binary.BigEndian.PutUint32(h[16:20], 3)
	binary.BigEndian.PutUint32(h[20:24], 600)
	in.Write(h)
	in.Write([]byte{2, 128})
	var out bytes.Buffer
	if err := convert(&in, &out, 1, "PageSize=Tiny"); err != nil {
		t.Fatal(err)
	}
	if got := out.Bytes()[4+cupsHeader2Size:]; !bytes.Equal(got, []byte{0, 0, 0}) {
		t.Fatalf("rows=%#v", got)
	}
}

func TestRotateMono180(t *testing.T) {
	// 10000001 / 01000000 becomes 00000010 / 10000001.
	in := []byte{0x81, 0x40}
	if got := rotateMono180(in, 8, 2); !bytes.Equal(got, []byte{0x02, 0x81}) {
		t.Fatalf("rotated=%#v", got)
	}
	// Exercise the non-byte-aligned path too.
	if got := rotateMono180([]byte{0x90}, 5, 1); !bytes.Equal(got, []byte{0x48}) {
		t.Fatalf("rotated 5-bit row=%#v", got)
	}
}

func TestLongEdgeRotatesOnlySecondPage(t *testing.T) {
	page := func(row []byte) []byte {
		one := syntheticURF(8, 1, [][]byte{row})
		return one[12:]
	}
	var in bytes.Buffer
	in.WriteString("UNIRAST\x00")
	binary.Write(&in, binary.BigEndian, uint32(2))
	in.Write(page([]byte{0, 255, 255, 255, 255, 255, 255, 255}))
	in.Write(page([]byte{0, 255, 255, 255, 255, 255, 255, 255}))
	var out bytes.Buffer
	if err := convert(&in, &out, 1, "PageSize=Tiny sides=two-sided-long-edge"); err != nil {
		t.Fatal(err)
	}
	data := out.Bytes()
	first := data[4+cupsHeader2Size]
	second := data[4+2*cupsHeader2Size+1]
	if first != 0x80 || second != 0x01 {
		t.Fatalf("first=%#02x second=%#02x", first, second)
	}
}

func TestA4UsesPPDImageableArea(t *testing.T) {
	p := urfPage{width: 4960, height: 7015, resolution: 600}
	g := geometry(p, "PageSize=A4")
	if g.left != 67 || g.top != 132 || g.width != 4825 || g.height != 6817 {
		t.Fatalf("geometry=%+v", g)
	}
	h := cupsHeader(p, g, 1, "PageSize=A4")
	get := func(off int) uint32 { return binary.LittleEndian.Uint32(h[off : off+4]) }
	if get(284) != 8 || get(288) != 8 || get(292) != 587 || get(296) != 826 {
		t.Fatalf("ImagingBoundingBox=%d %d %d %d", get(284), get(288), get(292), get(296))
	}
	if get(312) != 8 || get(316) != 8 || get(372) != 4825 || get(376) != 6817 || get(392) != 604 {
		t.Fatalf("Margins/bitmap=%d %d %d %d %d", get(312), get(316), get(372), get(376), get(392))
	}
}

func TestCropMonoRow(t *testing.T) {
	if got := cropMonoRow([]byte{0xaa, 0xcc}, 3, 8); !bytes.Equal(got, []byte{0x56}) {
		t.Fatalf("cropped=%#v", got)
	}
}

func TestA5AndLetterUsePPDImageableArea(t *testing.T) {
	a5 := geometry(urfPage{width: 3496, height: 4960, resolution: 600}, "media=iso_a5_148x210mm")
	if a5.width != 3367 || a5.height != 4758 || a5.pageWidth != 420 || a5.pageHeight != 595 {
		t.Fatalf("A5 geometry=%+v", a5)
	}
	letter := geometry(urfPage{width: 5100, height: 6600, resolution: 600}, "media=na_letter_8.5x11in")
	if letter.width != 4967 || letter.height != 6400 || letter.pageWidth != 612 || letter.pageHeight != 792 {
		t.Fatalf("Letter geometry=%+v", letter)
	}
}
