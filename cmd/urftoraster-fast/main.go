package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
)

const cupsHeader2Size = 1796

type urfPage struct {
	bits, colorSpace byte
	width, height    uint32
	resolution       uint32
}

type urfDecoder struct {
	r         *bufio.Reader
	pageCount uint32
	pagesRead uint32
}

func newURFDecoder(r io.Reader) (*urfDecoder, error) {
	b := bufio.NewReaderSize(r, 64*1024)
	header := make([]byte, 12)
	if _, err := io.ReadFull(b, header); err != nil {
		return nil, err
	}
	if string(header[:8]) != "UNIRAST\x00" {
		return nil, errors.New("not an Apple Raster stream")
	}
	return &urfDecoder{r: b, pageCount: binary.BigEndian.Uint32(header[8:12])}, nil
}

func (d *urfDecoder) nextPage() (urfPage, error) {
	if d.pageCount != ^uint32(0) && d.pagesRead >= d.pageCount {
		return urfPage{}, io.EOF
	}
	h := make([]byte, 32)
	if _, err := io.ReadFull(d.r, h); err != nil {
		return urfPage{}, err
	}
	p := urfPage{bits: h[0], colorSpace: h[1], width: binary.BigEndian.Uint32(h[12:16]), height: binary.BigEndian.Uint32(h[16:20]), resolution: binary.BigEndian.Uint32(h[20:24])}
	if (p.bits != 1 && p.bits != 8) || (p.colorSpace != 0 && p.colorSpace != 4) || p.width == 0 || p.height == 0 || p.resolution == 0 {
		return urfPage{}, fmt.Errorf("unsupported Apple Raster page: bits=%d colorspace=%d size=%dx%d resolution=%d", p.bits, p.colorSpace, p.width, p.height, p.resolution)
	}
	d.pagesRead++
	return p, nil
}

func (d *urfDecoder) readRows(p urfPage, emit func(uint32, []byte) error) error {
	bytesPerLine := int((p.width*uint32(p.bits) + 7) / 8)
	row := make([]byte, bytesPerLine)
	var y uint32
	for y < p.height {
		repeat, err := d.r.ReadByte()
		if err != nil {
			return err
		}
		for i := range row {
			row[i] = 0xff
		}
		pos := 0
		for pos < len(row) {
			code, err := d.r.ReadByte()
			if err != nil {
				return err
			}
			if code == 128 {
				break
			}
			if code&128 != 0 {
				n := 257 - int(code)
				if n > len(row)-pos {
					n = len(row) - pos
				}
				if _, err := io.ReadFull(d.r, row[pos:pos+n]); err != nil {
					return err
				}
				pos += n
			} else {
				n := int(code) + 1
				value, err := d.r.ReadByte()
				if err != nil {
					return err
				}
				if n > len(row)-pos {
					n = len(row) - pos
				}
				for i := 0; i < n; i++ {
					row[pos+i] = value
				}
				pos += n
			}
		}
		for n := uint32(0); n <= uint32(repeat) && y < p.height; n++ {
			if err := emit(y, row); err != nil {
				return err
			}
			y++
		}
	}
	return nil
}

var bayer4 = [4][4]byte{
	{8, 136, 40, 168},
	{200, 72, 232, 104},
	{56, 184, 24, 152},
	{248, 120, 216, 88},
}

var reverseByte = func() [256]byte {
	var table [256]byte
	for i := range table {
		v := byte(i)
		v = (v&0x55)<<1 | (v&0xaa)>>1
		v = (v&0x33)<<2 | (v&0xcc)>>2
		table[i] = v<<4 | v>>4
	}
	return table
}()

func monoRow(p urfPage, y uint32, in []byte) []byte {
	out := make([]byte, (p.width+7)/8)
	if p.bits == 1 {
		for i := range out {
			out[i] = ^in[i]
		}
		if rem := p.width & 7; rem != 0 {
			out[len(out)-1] &= 0xff << (8 - rem)
		}
		return out
	}
	for x := uint32(0); x < p.width; x++ {
		if in[x] < bayer4[y&3][x&3] {
			out[x>>3] |= 0x80 >> (x & 7)
		}
	}
	return out
}

// rotateMono180 compensates for the HL-L2300D's "cupsBackSide: Rotated"
// duplex geometry. The common byte-aligned page widths use the fast path.
func rotateMono180(page []byte, width, height uint32) []byte {
	stride := int((width + 7) / 8)
	out := make([]byte, len(page))
	pad := uint(stride*8 - int(width))
	for y := 0; y < int(height); y++ {
		src := page[y*stride : (y+1)*stride]
		dst := out[(int(height)-1-y)*stride : (int(height)-y)*stride]
		for x, value := range src {
			dst[stride-1-x] = reverseByte[value]
		}
		if pad != 0 {
			for x := 0; x < stride; x++ {
				dst[x] <<= pad
				if x+1 < stride {
					dst[x] |= dst[x+1] >> (8 - pad)
				}
			}
		}
	}
	return out
}

func cropMonoRow(row []byte, left, width uint32) []byte {
	out := make([]byte, (width+7)/8)
	shift := uint(left & 7)
	start := int(left >> 3)
	for i := range out {
		source := start + i
		out[i] = row[source] << shift
		if shift != 0 && source+1 < len(row) {
			out[i] |= row[source+1] >> (8 - shift)
		}
	}
	if rem := width & 7; rem != 0 {
		out[len(out)-1] &= 0xff << (8 - rem)
	}
	return out
}

type pageGeometry struct {
	left, top, width, height uint32
	pageWidth, pageHeight    float32
	bbox                     [4]float32
}

func geometry(p urfPage, options string) pageGeometry {
	name := pageName(p, options)
	type paperSpec struct {
		width, height float32
		bbox          [4]float32
	}
	specs := map[string]paperSpec{
		"A4":     {595, 842, [4]float32{8, 8, 587, 826}},
		"A5":     {420, 595, [4]float32{8, 8, 412, 579}},
		"Letter": {612, 792, [4]float32{8, 8, 604, 776}},
	}
	spec, ok := specs[name]
	if !ok {
		return pageGeometry{width: p.width, height: p.height, pageWidth: float32(p.width) * 72 / float32(p.resolution), pageHeight: float32(p.height) * 72 / float32(p.resolution), bbox: [4]float32{0, 0, float32(p.width) * 72 / float32(p.resolution), float32(p.height) * 72 / float32(p.resolution)}}
	}
	// Values from the brlaser v6 PPD: HWMargins 8 8 8 16.
	g := pageGeometry{pageWidth: spec.width, pageHeight: spec.height, bbox: spec.bbox}
	g.width = uint32((g.bbox[2]-g.bbox[0])*float32(p.resolution)/72 + 0.5)
	g.height = uint32((g.bbox[3]-g.bbox[1])*float32(p.resolution)/72 + 0.5)
	if g.width > p.width || g.height > p.height {
		return pageGeometry{width: p.width, height: p.height, pageWidth: spec.width, pageHeight: spec.height, bbox: [4]float32{0, 0, spec.width, spec.height}}
	}
	// Apple Raster is two pixels shorter than nominal A4 at 600 dpi. Split
	// the available crop in the same 8:8 and 16:8 ratios as the PPD margins.
	g.left = (p.width - g.width) / 2
	g.top = (p.height - g.height) * 2 / 3
	return g
}

func putString(h []byte, off int, value string) {
	copy(h[off:off+64], []byte(value))
}

func put32(h []byte, off int, value uint32) {
	binary.LittleEndian.PutUint32(h[off:off+4], value)
}

func putFloat32(h []byte, off int, value float32) {
	put32(h, off, math.Float32bits(value))
}

func option(options, key string) string {
	for _, field := range strings.Fields(options) {
		parts := strings.SplitN(field, "=", 2)
		if len(parts) == 2 && strings.EqualFold(parts[0], key) {
			return parts[1]
		}
	}
	return ""
}

func pageName(p urfPage, options string) string {
	for _, key := range []string{"PageSize", "media"} {
		if value := option(options, key); value != "" {
			switch strings.ToLower(value) {
			case "iso_a4_210x297mm", "a4":
				return "A4"
			case "iso_a5_148x210mm", "a5":
				return "A5"
			case "na_letter_8.5x11in", "letter":
				return "Letter"
			}
			return value
		}
	}
	w := p.width * 72 / p.resolution
	h := p.height * 72 / p.resolution
	if w >= 590 && w <= 600 && h >= 837 && h <= 847 {
		return "A4"
	}
	if w >= 607 && w <= 617 && h >= 787 && h <= 797 {
		return "Letter"
	}
	if w >= 415 && w <= 425 && h >= 590 && h <= 600 {
		return "A5"
	}
	return "A4"
}

func cupsHeader(p urfPage, g pageGeometry, copies uint32, options string) []byte {
	h := make([]byte, cupsHeader2Size)
	putString(h, 128, "Plain")
	duplex := strings.HasPrefix(option(options, "sides"), "two-sided") || strings.HasPrefix(option(options, "Duplex"), "Duplex")
	if duplex {
		put32(h, 272, 1)
	}
	if strings.Contains(option(options, "sides"), "short-edge") || strings.EqualFold(option(options, "Duplex"), "DuplexTumble") {
		put32(h, 368, 1)
	}
	put32(h, 276, p.resolution)
	put32(h, 280, p.resolution)
	put32(h, 284, uint32(g.bbox[0]))
	put32(h, 288, uint32(g.bbox[1]))
	put32(h, 292, uint32(g.bbox[2]))
	put32(h, 296, uint32(g.bbox[3]))
	put32(h, 312, uint32(g.bbox[0]))
	put32(h, 316, uint32(g.bbox[1]))
	put32(h, 340, copies)
	put32(h, 352, uint32(g.pageWidth))
	put32(h, 356, uint32(g.pageHeight))
	put32(h, 372, g.width)
	put32(h, 376, g.height)
	put32(h, 384, 1)
	put32(h, 388, 1)
	put32(h, 392, (g.width+7)/8)
	put32(h, 396, 0)
	put32(h, 400, 3)
	put32(h, 420, 1)
	putFloat32(h, 424, 1)
	putFloat32(h, 428, g.pageWidth)
	putFloat32(h, 432, g.pageHeight)
	for i, value := range g.bbox {
		putFloat32(h, 436+i*4, value)
	}
	putString(h, 1732, pageName(p, options))
	return h
}

func convert(in io.Reader, out io.Writer, copies uint32, options string) error {
	d, err := newURFDecoder(in)
	if err != nil {
		return err
	}
	if _, err := out.Write([]byte{'3', 'S', 'a', 'R'}); err != nil {
		return err
	}
	pages := 0
	rotateBacks := strings.Contains(strings.ToLower(option(options, "sides")), "two-sided-long-edge") || strings.EqualFold(option(options, "Duplex"), "DuplexNoTumble")
	for {
		p, err := d.nextPage()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		g := geometry(p, options)
		if _, err := out.Write(cupsHeader(p, g, copies, options)); err != nil {
			return err
		}
		rowForOutput := func(y uint32, row []byte) []byte {
			if y < g.top || y >= g.top+g.height {
				return nil
			}
			return cropMonoRow(monoRow(p, y, row), g.left, g.width)
		}
		if rotateBacks && pages&1 == 1 {
			stride := int((g.width + 7) / 8)
			page := make([]byte, 0, stride*int(g.height))
			if err := d.readRows(p, func(y uint32, row []byte) error {
				if cropped := rowForOutput(y, row); cropped != nil {
					page = append(page, cropped...)
				}
				return nil
			}); err != nil {
				return err
			}
			if _, err := out.Write(rotateMono180(page, g.width, g.height)); err != nil {
				return err
			}
		} else if err := d.readRows(p, func(y uint32, row []byte) error {
			cropped := rowForOutput(y, row)
			if cropped == nil {
				return nil
			}
			_, err := out.Write(cropped)
			return err
		}); err != nil {
			return err
		}
		pages++
		fmt.Fprintf(os.Stderr, "PAGE: %d %d\n", pages, copies)
	}
	if pages == 0 {
		return errors.New("Apple Raster stream has no pages")
	}
	return nil
}

func main() {
	if len(os.Args) != 6 && len(os.Args) != 7 {
		fmt.Fprintln(os.Stderr, "ERROR: urftoraster-fast job-id user title copies options [file]")
		os.Exit(1)
	}
	copies64, _ := strconv.ParseUint(os.Args[4], 10, 32)
	if copies64 == 0 {
		copies64 = 1
	}
	var in io.Reader = os.Stdin
	var file *os.File
	if len(os.Args) == 7 {
		var err error
		file, err = os.Open(os.Args[6])
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
			os.Exit(1)
		}
		defer file.Close()
		in = file
	}
	if err := convert(in, os.Stdout, uint32(copies64), os.Args[5]); err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: urftoraster-fast: %v\n", err)
		os.Exit(1)
	}
}
