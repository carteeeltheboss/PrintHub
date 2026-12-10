package main

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const urfFormat = "image/urf"
const pwgFormat = "image/pwg-raster"

type nativePage struct {
	width, height, xdpi, ydpi, bits, channels, rowBytes int
	blackIsHigh                                         bool
}

func readNativeHeader(r io.Reader, format string) (nativePage, error) {
	var h [1796]byte
	size := len(h)
	if format == urfFormat {
		size = 32
	}
	if _, err := io.ReadFull(r, h[:size]); err != nil {
		return nativePage{}, err
	}
	v := func(n int) int { return int(binary.BigEndian.Uint32(h[n : n+4])) }
	p := nativePage{}
	if format == urfFormat {
		p.width, p.height, p.xdpi, p.ydpi, p.bits = v(12), v(16), v(20), v(20), int(h[0])
		if h[2] > 1 {
			return p, errors.New("native printing supports one-sided jobs")
		}
		switch h[1] {
		case 0, 4:
			p.channels = 1
		case 1, 5:
			p.channels = 3
		default:
			return p, errors.New("unsupported URF color space")
		}
	} else {
		p.width, p.height, p.xdpi, p.ydpi, p.bits = v(372), v(376), v(276), v(280), v(388)
		if v(272) != 0 || v(396) != 0 {
			return p, errors.New("PWG raster must be one-sided and chunky")
		}
		switch v(400) {
		case 0, 18:
			p.channels = 1
		case 3:
			p.channels, p.blackIsHigh = 1, true
		case 1, 19:
			p.channels = 3
		default:
			return p, errors.New("unsupported PWG color space")
		}
	}
	if p.width < 1 || p.width > 7200 || p.height < 1 || p.height > 9000 ||
		p.xdpi < 150 || p.xdpi > 600 || p.ydpi < 150 || p.ydpi > 600 ||
		(p.channels == 1 && p.bits != 1 && p.bits != 8) || (p.channels == 3 && p.bits != 24) {
		return p, errors.New("unsupported native raster dimensions or depth")
	}
	p.rowBytes = (p.width*p.bits + 7) / 8
	if format == pwgFormat && v(392) != p.rowBytes {
		return p, errors.New("invalid PWG row size")
	}
	return p, nil
}

func readNativeRow(r *bufio.Reader, row []byte, p nativePage) (int, error) {
	repeat, err := r.ReadByte()
	if err != nil {
		return 0, err
	}
	pixel := max(1, p.bits/8)
	for offset := 0; offset < len(row); {
		code, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		if code == 128 {
			white := byte(255)
			if p.blackIsHigh {
				white = 0
			}
			for i := offset; i < len(row); i++ {
				row[i] = white
			}
			break
		}
		if code > 128 {
			size := (257 - int(code)) * pixel
			if size > len(row)-offset {
				return 0, errors.New("raster literal overruns a row")
			}
			if _, err := io.ReadFull(r, row[offset:offset+size]); err != nil {
				return 0, err
			}
			offset += size
		} else {
			size := (int(code) + 1) * pixel
			if size > len(row)-offset {
				return 0, errors.New("raster repeat overruns a row")
			}
			if _, err := io.ReadFull(r, row[offset:offset+pixel]); err != nil {
				return 0, err
			}
			for i := offset + pixel; i < offset+size; i++ {
				row[i] = row[i-pixel]
			}
			offset += size
		}
	}
	return int(repeat) + 1, nil
}

func (p nativePage) gray(row []byte, x int) byte {
	switch p.bits {
	case 1:
		high := row[x/8]&(128>>uint(x%8)) != 0
		if high == p.blackIsHigh {
			return 0
		}
		return 255
	case 8:
		if p.blackIsHigh {
			return 255 - row[x]
		}
		return row[x]
	default:
		i := x * 3
		return byte((77*int(row[i]) + 150*int(row[i+1]) + 29*int(row[i+2])) >> 8)
	}
}

var nativeMatrix = [16]int{8, 136, 40, 168, 200, 72, 232, 104, 56, 184, 24, 152, 248, 120, 216, 88}

func writeNativePage(ctx context.Context, r *bufio.Reader, w io.Writer, p nativePage, l rasterLayout) error {
	raw := make([]byte, p.rowBytes)
	stride := (l.Width + 7) / 8
	packed := make([]byte, stride*4)
	blank := make([]byte, stride)
	columns := make([]int, l.Width)
	for x := range columns {
		columns[x] = x * p.width / l.Width
	}
	for y, printed := 0, 0; y < p.height; {
		if err := ctx.Err(); err != nil {
			return err
		}
		repeated, err := readNativeRow(r, raw, p)
		if err != nil {
			return err
		}
		y += repeated
		if y > p.height {
			return errors.New("raster repeat overruns a page")
		}
		next := (y*l.Height + p.height - 1) / p.height
		clear(packed)
		if next > 96 && printed < l.Height-96 {
			for x := l.ClipX; x < l.Width-l.ClipX; x++ {
				gray := int(p.gray(raw, columns[x]))
				if gray >= 248 {
					continue
				}
				for phase := 0; phase < 4; phase++ {
					if gray < nativeMatrix[phase*4+x%4] {
						packed[phase*stride+x/8] |= 128 >> uint(x%8)
					}
				}
			}
		}
		for ; printed < next; printed++ {
			line := packed[(printed%4)*stride : ((printed%4)+1)*stride]
			if printed < 96 || printed >= l.Height-96 {
				if _, err := w.Write(blank); err != nil {
					return err
				}
			} else if _, err := w.Write(line); err != nil {
				return err
			}
		}
	}
	return nil
}

type rasterBudget struct {
	w         io.Writer
	remaining *int64
}

func (b rasterBudget) Write(p []byte) (int, error) {
	if int64(len(p)) > *b.remaining {
		return 0, errors.New("native raster spool exceeds 24 MiB")
	}
	n, err := b.w.Write(p)
	*b.remaining -= int64(n)
	return n, err
}

func receiveNativeRaster(ctx context.Context, r *bufio.Reader, dir, format string, o *Options) ([]int, error) {
	header, err := r.Peek(4)
	if err != nil {
		return nil, err
	}
	sniff := map[string]string{"UNIR": urfFormat, "RaS2": pwgFormat}[string(header)]
	if sniff == "" || (format != "" && format != "application/octet-stream" && format != sniff) {
		return nil, errors.New("expected Apple Raster or PWG Raster")
	}
	r.Discard(4)
	if sniff == urfFormat {
		var tail [8]byte
		if _, err := io.ReadFull(r, tail[:]); err != nil {
			return nil, err
		}
		if string(tail[:4]) != "AST\x00" {
			return nil, errors.New("invalid Apple Raster signature")
		}
	}
	budget := int64(maxRasterUpload)
	var pages []int
	for number := 1; ; number++ {
		p, err := readNativeHeader(r, sniff)
		if err == io.EOF && len(pages) > 0 {
			return pages, nil
		}
		if err != nil {
			return nil, err
		}
		if number > maxPages || number*o.Copies > maxImpressions {
			return nil, errors.New("too many pages or impressions")
		}
		if number == 1 && o.Paper == "" {
			for _, name := range []string{"A4", "Letter", "A5", "Legal"} {
				o.Paper = name
				if nativeSizeMatches(p, layoutFor(*o)) {
					break
				}
			}
		}
		layout := layoutFor(*o)
		if !nativeSizeMatches(p, layout) {
			return nil, errors.New("native raster size does not match a supported paper size")
		}
		f, err := os.OpenFile(filepath.Join(dir, fmt.Sprintf("%d.gz", number)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		z, err := gzip.NewWriterLevel(rasterBudget{f, &budget}, gzip.BestSpeed)
		if err != nil {
			f.Close()
			return nil, err
		}
		err = writeNativePage(ctx, r, z, p, layout)
		if err = errors.Join(err, z.Close(), f.Close()); err != nil {
			return nil, err
		}
		pages = append(pages, number)
	}
}

func nativeSizeMatches(p nativePage, l rasterLayout) bool {
	dx := p.width*600/p.xdpi - l.Width
	dy := p.height*600/p.ydpi - l.Height
	return dx >= -72 && dx <= 72 && dy >= -72 && dy <= 72
}
