package main

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestNokiaRasterPlan(t *testing.T) {
	o := defaultOptions()
	o.Paper, o.Range = "Legal", "3,1-2,1"
	p, err := planRaster(rasterMetadata{TotalPages: 4, Options: o})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.Pages, []int{1, 2, 3}) || p.Layout != (rasterLayout{5100, 8400, 600, 96, 5}) {
		t.Fatalf("unexpected raster plan: %+v", p)
	}
	o.Range = "5"
	if _, err := planRaster(rasterMetadata{TotalPages: 4, Options: o}); err == nil {
		t.Fatal("out-of-range page accepted")
	}
}

func TestRasterLengthAndSpooling(t *testing.T) {
	layout := rasterLayout{Width: 24, Height: 2}
	dir := t.TempDir()
	for _, length := range []int{5, 6, 7} {
		var compressed bytes.Buffer
		w := gzip.NewWriter(&compressed)
		data := bytes.Repeat([]byte{0x81}, length)
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "1.gz")
		err := storeRaster(path, bytes.NewReader(compressed.Bytes()), layout.pageBytes())
		if length != 6 && err == nil {
			t.Fatalf("accepted %d-byte raster", length)
		}
		if length == 6 {
			if err != nil {
				t.Fatal(err)
			}
			var stream bytes.Buffer
			if err := writePBM(&stream, dir, []int{1}, layout); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(stream.Bytes(), append([]byte("P4\n24 2\n"), data...)) {
				t.Fatal("incorrect PBM stream")
			}
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}
