package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/OpenPrinting/goipp"
	"github.com/miekg/dns"
)

func nativeFixture(format string) []byte {
	b := new(bytes.Buffer)
	if format == urfFormat {
		b.WriteString("UNIRAST\x00")
		b.Write([]byte{0, 0, 0, 1})
		h := make([]byte, 32)
		h[0], h[2] = 8, 1
		binary.BigEndian.PutUint32(h[12:], 2480)
		binary.BigEndian.PutUint32(h[16:], 3508)
		binary.BigEndian.PutUint32(h[20:], 300)
		b.Write(h)
	} else {
		b.WriteString("RaS2")
		h := make([]byte, 1796)
		copy(h, "PwgRaster")
		for k, v := range map[int]uint32{276: 300, 280: 300, 372: 2480, 376: 3508, 384: 8, 388: 8, 392: 2480, 400: 18} {
			binary.BigEndian.PutUint32(h[k:], v)
		}
		b.Write(h)
	}
	for remaining := 3508; remaining > 0; {
		repeat := min(remaining, 256)
		b.WriteByte(byte(repeat - 1))
		b.WriteByte(128)
		remaining -= repeat
	}
	return b.Bytes()
}

func TestNativeRasterFormats(t *testing.T) {
	for _, format := range []string{urfFormat, pwgFormat} {
		dir := t.TempDir()
		o := Options{Copies: 1, Resolution: "600x600dpi"}
		pages, err := receiveNativeRaster(context.Background(), bufio.NewReader(bytes.NewReader(nativeFixture(format))), dir, format, &o)
		if err != nil || len(pages) != 1 || o.Paper != "A4" {
			t.Fatalf("%s: %v %v %+v", format, pages, err, o)
		}
		if _, err := os.Stat(filepath.Join(dir, "1.gz")); err != nil {
			t.Fatal(err)
		}
	}
}
func TestNativePrintJob(t *testing.T) {
	m := newTestManager(t, &mockBackend{})
	n := newNativeIPP(m, t.TempDir(), "192.168.1.254:8088")
	req := goipp.NewRequest(goipp.DefaultVersion, goipp.OpPrintJob, 71)
	req.Operation = goipp.Attributes{ippText("document-format", goipp.TagMimeType, urfFormat)}
	payload, err := req.EncodeBytes()
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "http://192.168.1.254:8088/ipp/print", bytes.NewReader(append(payload, nativeFixture(urfFormat)...)))
	request.Header.Set("Content-Type", "application/ipp")
	w := httptest.NewRecorder()
	n.ServeHTTP(w, request)
	res := new(goipp.Message)
	if err := res.DecodeBytes(w.Body.Bytes()); err != nil {
		t.Fatal(err)
	}
	if res.Code != goipp.Code(goipp.StatusOk) || res.RequestID != 71 || len(res.Job) == 0 {
		t.Fatalf("invalid response: %+v", res)
	}
	jobs := m.list()
	if len(jobs) != 1 || jobs[0].NativeID == 0 {
		t.Fatalf("missing native job: %+v", jobs)
	}
	waitStatus(t, m, jobs[0].ID, "finished", 1)
}
func TestNativeAirPrintDiscovery(t *testing.T) {
	a := makePrintAnnouncement(netip.MustParseAddr("192.168.1.254"), 8088, "test")
	q := new(dns.Msg)
	q.SetQuestion(universalIPP, dns.TypePTR)
	r, _ := a.response(q, false)
	if len(r.Answer) != 1 || len(r.Extra) != 3 {
		t.Fatalf("invalid AirPrint response: %s", r)
	}
	data, err := r.Pack()
	if err != nil {
		t.Fatal(err)
	}
	if err := new(dns.Msg).Unpack(data); err != nil {
		t.Fatal(err)
	}
}

func TestIPPRequestedAttributes(t *testing.T) {
	a := goipp.Attributes{ippText("printer-name", goipp.TagName, "Example"), ippText("media-col-database", goipp.TagKeyword, "test")}
	if result := selectPrinterAttributes(a, nil); len(result) != 1 || result[0].Name != "printer-name" {
		t.Fatal(result)
	}
	query := ippText("requested-attributes", goipp.TagKeyword, "media-col-database")
	if result := selectPrinterAttributes(a, query.Values); len(result) != 1 || result[0].Name != "media-col-database" {
		t.Fatal(result)
	}
}
