package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPageSelection(t *testing.T) {
	p, e := parsePages("7,1-3,2,5", 7)
	if e != nil || !reflect.DeepEqual(p, []int{1, 2, 3, 5, 7}) {
		t.Fatalf("%v %v", p, e)
	}
	a, b, u := splitDuplex(p)
	if !reflect.DeepEqual(a, []int{1, 3, 7}) || !reflect.DeepEqual(b, []int{2, 5}) || u != 7 {
		t.Fatalf("front %v back %v unpaired %v", a, b, u)
	}
	for _, s := range []string{"0", "8", "3-1", "x", "1;ls", "1,,2"} {
		if _, e := parsePages(s, 7); e == nil {
			t.Fatal("accepted invalid range", s)
		}
	}
}
func defaultOptions() Options {
	return Options{Printer: "HP1018", Copies: 2, Paper: "A4", Orientation: "auto", Sides: "long", BackOrder: "reverse", Quality: "normal", Resolution: "600x600dpi", Fit: true}
}
func TestLPArguments(t *testing.T) {
	o := defaultOptions()
	a := lpArgs("/tmp/print.pdf", Pass{Pages: []int{2, 5}, Reverse: true, Options: o, Title: "back"})
	s := strings.Join(a, " ")
	for _, want := range []string{"-d HP1018", "-n 1", "page-ranges=2,5", "outputorder=reverse", "sides=one-sided", "media=A4", "Quality=normal", "Resolution=600x600dpi", "fit-to-page", "-- /tmp/print.pdf"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %v", want, a)
		}
	}
	o.Printer = "-x"
	if o.validate() == nil {
		t.Fatal("accepted invalid printer")
	}
}
func TestIPPDecode(t *testing.T) {
	b := new(bytes.Buffer)
	b.Write([]byte{1, 1, 0, 0, 0, 0, 0, 1, 2, 0x23})
	binary.Write(b, binary.BigEndian, uint16(len("job-state")))
	b.WriteString("job-state")
	binary.Write(b, binary.BigEndian, uint16(4))
	binary.Write(b, binary.BigEndian, uint32(9))
	b.WriteByte(3)
	s, e := decodeIPPState(b.Bytes())
	if s != 9 || e != nil {
		t.Fatal(s, e)
	}
	for i := 0; i < len(b.Bytes())-1; i++ {
		_, _ = decodeIPPState(b.Bytes()[:i])
	}
}

type mockBackend struct {
	mu     sync.Mutex
	passes []Pass
	block  bool
}

func (b *mockBackend) Printers(context.Context) ([]Printer, error) {
	return []Printer{{ID: "HP1018", Description: "HP LaserJet 1018", State: "idle", HP1018: true}}, nil
}
func (b *mockBackend) Prepare(context.Context, string) error { return nil }
func (b *mockBackend) Print(ctx context.Context, path string, p Pass, update func(string, string)) error {
	b.mu.Lock()
	b.passes = append(b.passes, p)
	n := len(b.passes)
	b.mu.Unlock()
	update(fmt.Sprintf("HP1018-%d", n), p.Title)
	if b.block {
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}
func (b *mockBackend) all() []Pass {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]Pass(nil), b.passes...)
}
func waitStatus(t *testing.T, m *Manager, id, status string, copyNo int) Job {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		for _, j := range m.list() {
			if j.ID == id && j.Status == status && (copyNo == 0 || j.Copy == copyNo) {
				return j
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("job %s did not reach %s: %+v", id, status, m.list())
	return Job{}
}
func newTestManager(t *testing.T, b Backend) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	m := newManager(ctx, b, "")
	t.Cleanup(func() { cancel(); m.wg.Wait() })
	return m
}
func testPDF(n int) []byte {
	b := new(bytes.Buffer)
	b.WriteString("%PDF-1.4\n")
	kids := []string{}
	for i := 0; i < n; i++ {
		kids = append(kids, fmt.Sprintf("%d 0 R", i+3))
	}
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", n, strings.Join(kids, " "))}
	for i := 0; i < n; i++ {
		objects = append(objects, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << >> >>")
	}
	offsets := []int{0}
	for i, o := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, o := range offsets[1:] {
		fmt.Fprintf(b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return b.Bytes()
}
func upload(t *testing.T, h http.Handler, o Options, pdf []byte) *httptest.ResponseRecorder {
	t.Helper()
	body := new(bytes.Buffer)
	m := multipart.NewWriter(body)
	p, _ := m.CreateFormFile("pdf", "example.pdf")
	p.Write(pdf)
	v, _ := json.Marshal(o)
	m.WriteField("options", string(v))
	m.Close()
	r := httptest.NewRequest("POST", "/api/jobs", body)
	r.Header.Set("Content-Type", m.FormDataContentType())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func TestHTTPDuplexFullFlow(t *testing.T) {
	if _, e := exec.LookPath("pdfinfo"); e != nil {
		t.Skip("pdfinfo missing")
	}
	b := &mockBackend{}
	m := newTestManager(t, b)
	dir := t.TempDir()
	h := handler(m, dir)
	w := upload(t, h, defaultOptions(), []byte("not pdf"))
	if w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = upload(t, h, defaultOptions(), testPDF(5))
	if w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	var v map[string]string
	json.Unmarshal(w.Body.Bytes(), &v)
	id := v["id"]
	for i := 1; i <= 2; i++ {
		j := waitStatus(t, m, id, "awaiting-paper", i)
		if j.Unpaired != 5 {
			t.Fatal(j)
		}
		if len(b.all()) != 2*i-1 {
			t.Fatal("back pass started early")
		}
		r := httptest.NewRequest("POST", "/api/jobs/"+id+"/continue", nil)
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	waitStatus(t, m, id, "finished", 2)
	p := b.all()
	if len(p) != 4 || !reflect.DeepEqual(p[0].Pages, []int{1, 3, 5}) || !reflect.DeepEqual(p[1].Pages, []int{2, 4}) || !p[1].Reverse || p[0].Reverse {
		t.Fatalf("unexpected passes: %+v", p)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		files, _ := os.ReadDir(dir)
		if len(files) == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("temporary file not removed")
}
func TestHistorySurvivesRestart(t *testing.T) {
	if _, err := exec.LookPath("pdfinfo"); err != nil {
		t.Skip("pdfinfo missing")
	}
	path := filepath.Join(t.TempDir(), "history.json")
	dir := t.TempDir()
	ctx, stop := context.WithCancel(context.Background())
	m := newManager(ctx, &mockBackend{}, path)
	defer func() {
		stop()
		m.wg.Wait()
	}()

	options := defaultOptions()
	options.Sides = "single"
	options.Range = "2,1"
	w := upload(t, handler(m, dir), options, testPDF(3))
	if w.Code != http.StatusAccepted {
		t.Fatal(w.Code, w.Body.String())
	}
	var accepted struct{ ID string }
	if err := json.Unmarshal(w.Body.Bytes(), &accepted); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, m, accepted.ID, "finished", 2)
	stop()
	m.wg.Wait()

	restartCtx, stopRestart := context.WithCancel(context.Background())
	restarted := newManager(restartCtx, &mockBackend{}, path)
	defer func() {
		stopRestart()
		restarted.wg.Wait()
	}()
	w = httptest.NewRecorder()
	handler(restarted, dir).ServeHTTP(w, httptest.NewRequest("GET", "/api/history", nil))
	var jobs []Job
	if err := json.Unmarshal(w.Body.Bytes(), &jobs); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusOK || len(jobs) != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	job := jobs[0]
	if job.ID != accepted.ID || job.Name != "example.pdf" || job.Status != "finished" ||
		job.Options != options || job.TotalPages != 3 || !reflect.DeepEqual(job.Selected, []int{1, 2}) {
		t.Fatalf("saved history differs from submitted job: %+v", job)
	}
}

func TestCancellationAndQueue(t *testing.T) {
	b := &mockBackend{block: true}
	m := newTestManager(t, b)
	o := defaultOptions()
	o.Copies = 1
	o.Sides = "single"
	j := &Job{ID: "first", Options: o, Selected: []int{1}, path: t.TempDir() + "/file"}
	if e := m.add(j); e != nil {
		t.Fatal(e)
	}
	waitStatus(t, m, "first", "printing", 1)
	for i := 0; i < 4; i++ {
		if e := m.add(&Job{ID: fmt.Sprint(i), Options: o, Selected: []int{1}}); e != nil {
			t.Fatal(e)
		}
	}
	if e := m.add(&Job{ID: "overflow", Options: o}); e == nil {
		t.Fatal("queue overflow accepted")
	}
	if e := m.action("0", "cancel"); e != nil {
		t.Fatal(e)
	}
	if e := m.action("first", "cancel"); e != nil {
		t.Fatal(e)
	}
	waitStatus(t, m, "first", "cancelled", 1)
	waitStatus(t, m, "0", "cancelled", 0)
	waitStatus(t, m, "1", "printing", 1)
}

func TestNokiaLANHostAlias(t *testing.T) {
	backend := &NokiaBackend{lan: "192.168.1.0/24", address: "192.168.1.254:8088", aliasAddress: "printer.lan:8088"}
	h := handler(newTestManager(t, backend), t.TempDir())
	for _, trial := range []struct {
		host, peer string
		want       int
	}{
		{"192.168.1.254:8088", "192.168.1.10:1234", http.StatusOK},
		{"Printer.LAN:8088", "192.168.1.10:1234", http.StatusOK},
		{"printer.lan:8088", "192.168.2.10:1234", http.StatusForbidden},
		{"other.lan:8088", "192.168.1.10:1234", http.StatusForbidden},
		{"printer.lan:80", "192.168.1.10:1234", http.StatusForbidden},
	} {
		r := httptest.NewRequest(http.MethodGet, "http://"+trial.host+"/", nil)
		r.RemoteAddr = trial.peer
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != trial.want {
			t.Errorf("%s from %s: got %d, want %d", trial.host, trial.peer, w.Code, trial.want)
		}
	}
}
