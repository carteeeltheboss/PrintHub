package main

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed web/*
var assets embed.FS

const maxPDF = 20 << 20
const maxPages = 200
const maxJobs = 5
const maxImpressions = 500

type Options struct {
	Printer      string `json:"printer"`
	Copies       int    `json:"copies"`
	Range        string `json:"range"`
	Paper        string `json:"paper"`
	Orientation  string `json:"orientation"`
	Sides        string `json:"sides"`
	BackOrder    string `json:"backOrder"`
	Quality      string `json:"quality"`
	Resolution   string `json:"resolution"`
	RenderDetail string `json:"renderDetail,omitempty"`
	Fit          bool   `json:"fit"`
}
type Printer struct {
	Connection  string `json:"connection,omitempty"`
	ID          string `json:"id"`
	Description string `json:"description"`
	State       string `json:"state"`
	HP1018      bool   `json:"hp1018"`
}
type Pass struct {
	Pages   []int
	Reverse bool
	Options Options
	Title   string
}
type Backend interface {
	Printers(context.Context) ([]Printer, error)
	Prepare(context.Context, string) error
	Print(context.Context, string, Pass, func(string, string)) error
}
type Job struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Options    Options   `json:"options"`
	TotalPages int       `json:"totalPages"`
	Selected   []int     `json:"selected"`
	Front      []int     `json:"front,omitempty"`
	Back       []int     `json:"back,omitempty"`
	Unpaired   int       `json:"unpaired,omitempty"`
	Status     string    `json:"status"`
	Message    string    `json:"message"`
	NativeID   int       `json:"nativeId,omitempty"`
	CUPSJob    string    `json:"cupsJob,omitempty"`
	Copy       int       `json:"copy"`
	Created    time.Time `json:"created"`
	Updated    time.Time `json:"updated"`
	path       string
	ctx        context.Context
	cancel     context.CancelFunc
	confirm    chan struct{}
}
type Manager struct {
	historyPath string
	mu          sync.Mutex
	jobs        []*Job
	queue       chan *Job
	uploads     chan struct{}
	backend     Backend
	ctx         context.Context
	wg          sync.WaitGroup
}

func newManager(ctx context.Context, b Backend, historyPath string) *Manager {
	m := &Manager{queue: make(chan *Job, maxJobs), uploads: make(chan struct{}, 2), backend: b, ctx: ctx}
	if historyPath != "" {
		jobs, err := loadHistory(historyPath)
		if err != nil {
			log.Printf("Load job history: %v", err)
		} else {
			m.jobs = jobs
			m.historyPath = historyPath
		}
	}
	if _, ok := b.(*NokiaBackend); ok {
		m.uploads = make(chan struct{}, 1)
	}
	m.wg.Add(1)
	go m.worker()
	return m
}
func terminal(s string) bool { return s == "finished" || s == "failed" || s == "cancelled" }
func (m *Manager) update(j *Job, status, msg, id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j.Status == "cancelling" && status != "cancelled" && status != "failed" && status != "finished" {
		return
	}
	wasTerminal := terminal(j.Status)
	j.Status = status
	j.Message = msg
	if id != "" {
		j.CUPSJob = id
	}
	j.Updated = time.Now()
	if !wasTerminal && terminal(status) && m.historyPath != "" {
		if err := saveHistory(m.historyPath, m.completedJobs()); err != nil {
			log.Printf("Save job history: %v", err)
		}
	}
}
func (m *Manager) list() []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Job, 0, len(m.jobs))
	for _, j := range m.jobs {
		out = append(out, *j)
	}
	return out
}
func (m *Manager) add(j *Job) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, x := range m.jobs {
		if !terminal(x.Status) {
			n++
		}
	}
	if n >= maxJobs {
		return errors.New("Queue full (5 jobs); try again later")
	}
	j.ctx, j.cancel = context.WithCancel(m.ctx)
	j.confirm = make(chan struct{}, 1)
	j.Created = time.Now()
	j.Updated = j.Created
	j.Status = "queued"
	j.Message = "Waiting for the printer"
	select {
	case m.queue <- j:
	default:
		j.cancel()
		return errors.New("Queue full; try again shortly")
	}
	m.jobs = append([]*Job{j}, m.jobs...)
	if len(m.jobs) > historyLimit+maxJobs {
		m.jobs = m.jobs[:historyLimit+maxJobs]
	}
	return nil
}
func (m *Manager) action(id, action string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if j.ID != id {
			continue
		}
		switch action {
		case "cancel":
			if terminal(j.Status) {
				return errors.New("Job has already ended")
			}
			j.Status = "cancelling"
			j.Message = "Cancellation requested; already printed pages cannot be recalled"
			j.Updated = time.Now()
			j.cancel()
			return nil
		case "continue":
			if j.Status != "awaiting-paper" {
				return errors.New("Job is not waiting for paper")
			}
			j.Status = "printing"
			j.Message = "Paper confirmed; starting second side"
			j.Updated = time.Now()
			j.confirm <- struct{}{}
			return nil
		}
	}
	return errors.New("Job not found")
}
func (m *Manager) worker() {
	defer m.wg.Done()
	for {
		select {
		case <-m.ctx.Done():
			return
		case j := <-m.queue:
			m.run(j)
		}
	}
}
func (m *Manager) run(j *Job) {
	defer os.RemoveAll(j.path)
	defer j.cancel()
	finish := func(err error) {
		os.RemoveAll(j.path)
		if j.ctx.Err() != nil {
			m.update(j, "cancelled", "Cancelled; check the printer for any sheets already sent", "")
		} else if err != nil {
			m.update(j, "failed", err.Error(), "")
		} else {
			message := "All passes ended in CUPS; verify the physical output"
			if _, ok := m.backend.(*NokiaBackend); ok {
				message = "All passes sent to HP1018; verify the physical output"
			}
			m.update(j, "finished", message, "")
		}
	}
	if j.ctx.Err() != nil {
		finish(j.ctx.Err())
		return
	}
	printPass := func(pages []int, reverse bool, title string) error {
		if j.ctx.Err() != nil {
			return j.ctx.Err()
		}
		ctx, cancel := context.WithTimeout(j.ctx, 20*time.Minute)
		defer cancel()
		m.update(j, "preparing", "Checking printer and firmware", "")
		if err := m.backend.Prepare(ctx, j.Options.Printer); err != nil {
			return err
		}
		m.update(j, "printing", title, "")
		return m.backend.Print(ctx, j.path, Pass{Pages: pages, Reverse: reverse, Options: j.Options, Title: title}, func(id, msg string) { m.update(j, "printing", msg, id) })
	}
	for copyNo := 1; copyNo <= j.Options.Copies; copyNo++ {
		m.mu.Lock()
		j.Copy = copyNo
		m.mu.Unlock()
		prefix := fmt.Sprintf("Copy %d/%d", copyNo, j.Options.Copies)
		if len(j.Back) == 0 {
			if err := printPass(j.Selected, false, prefix+" - single-sided"); err != nil {
				finish(err)
				return
			}
			continue
		}
		if err := printPass(j.Front, false, prefix+" - front sides"); err != nil {
			finish(err)
			return
		}
		m.update(j, "awaiting-paper", prefix+" - inspect the fronts, reload the stack, then continue", "")
		timer := time.NewTimer(30 * time.Minute)
		select {
		case <-j.ctx.Done():
			timer.Stop()
			finish(j.ctx.Err())
			return
		case <-timer.C:
			finish(errors.New("Manual duplex timed out after 30 minutes; back sides were not sent"))
			return
		case <-j.confirm:
			timer.Stop()
		}
		if err := printPass(j.Back, j.Options.BackOrder == "reverse", prefix+" - back sides"); err != nil {
			finish(err)
			return
		}
	}
	finish(nil)
}
func parsePages(s string, n int) ([]int, error) {
	if n < 1 || n > maxPages {
		return nil, fmt.Errorf("PDF must contain 1-%d pages", maxPages)
	}
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "all") {
		out := make([]int, n)
		for i := range out {
			out[i] = i + 1
		}
		return out, nil
	}
	if len(s) > 1000 {
		return nil, errors.New("Page range too long")
	}
	seen := make([]bool, n+1)
	for _, part := range strings.Split(s, ",") {
		a := strings.Split(strings.TrimSpace(part), "-")
		if len(a) > 2 {
			return nil, errors.New("Invalid page range; use 1-3,5")
		}
		lo, err := strconv.Atoi(strings.TrimSpace(a[0]))
		if err != nil {
			return nil, errors.New("Invalid page number")
		}
		hi := lo
		if len(a) == 2 {
			hi, err = strconv.Atoi(strings.TrimSpace(a[1]))
			if err != nil {
				return nil, errors.New("Invalid page number")
			}
		}
		if lo < 1 || hi < lo || hi > n {
			return nil, fmt.Errorf("Page range must be between 1 and %d, ascending", n)
		}
		for i := lo; i <= hi; i++ {
			seen[i] = true
		}
	}
	out := []int{}
	for i := 1; i <= n; i++ {
		if seen[i] {
			out = append(out, i)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("No pages selected")
	}
	return out, nil
}
func splitDuplex(p []int) (front, back []int, unpaired int) {
	for i, v := range p {
		if i%2 == 0 {
			front = append(front, v)
		} else {
			back = append(back, v)
		}
	}
	if len(p)%2 != 0 {
		unpaired = p[len(p)-1]
	}
	return
}
func in(v string, allowed ...string) bool {
	for _, x := range allowed {
		if v == x {
			return true
		}
	}
	return false
}

var queueName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,126}$`)

func (o Options) validate() error {
	if !queueName.MatchString(o.Printer) || o.Copies < 1 || o.Copies > 20 || !in(o.Paper, "A4", "A5", "Letter", "Legal") || !in(o.Orientation, "auto", "portrait", "landscape") || !in(o.Sides, "single", "long", "short") || !in(o.BackOrder, "normal", "reverse") || !in(o.Quality, "default", "draft", "normal") || !in(o.Resolution, "default", "600x600dpi", "1200x600dpi") {
		return errors.New("Invalid printing options")
	}
	return nil
}
func token(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func jsonOut(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, code int, err error) {
	jsonOut(w, code, map[string]string{"error": err.Error()})
}
func (m *Manager) submit(w http.ResponseWriter, r *http.Request, dir string) {
	select {
	case m.uploads <- struct{}{}:
		defer func() { <-m.uploads }()
	default:
		fail(w, 429, errors.New("Too many uploads; try again shortly"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPDF+(64<<10))
	if err := r.ParseMultipartForm(64 << 10); err != nil {
		fail(w, 400, errors.New("Invalid upload or file larger than 20 MiB"))
		return
	}
	defer r.MultipartForm.RemoveAll()
	var o Options
	if err := json.Unmarshal([]byte(r.FormValue("options")), &o); err != nil {
		fail(w, 400, errors.New("Invalid options"))
		return
	}
	if err := o.validate(); err != nil {
		fail(w, 400, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	printers, err := m.backend.Printers(ctx)
	if err != nil {
		fail(w, 503, err)
		return
	}
	var selected *Printer
	for _, p := range printers {
		if p.ID == o.Printer {
			pp := p
			selected = &pp
			break
		}
	}
	if selected == nil {
		fail(w, 400, errors.New("Printer is not registered"))
		return
	}
	if !selected.HP1018 && (o.Resolution != "default" || o.Quality != "default") {
		fail(w, 400, errors.New("Use default quality and resolution for unverified printer models"))
		return
	}
	f, header, err := r.FormFile("pdf")
	if err != nil {
		fail(w, 400, errors.New("Select a PDF"))
		return
	}
	defer f.Close()
	if header.Size > maxPDF {
		fail(w, 413, errors.New("PDF exceeds 20 MiB"))
		return
	}
	tmp, err := os.CreateTemp(dir, "upload-*.pdf")
	if err != nil {
		fail(w, 500, errors.New("Cannot create temporary file"))
		return
	}
	path := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			os.Remove(path)
		}
	}()
	n, err := io.Copy(tmp, io.LimitReader(f, maxPDF+1))
	closeErr := tmp.Close()
	if err != nil || closeErr != nil || n > maxPDF || n < 5 {
		fail(w, 400, errors.New("Invalid PDF upload"))
		return
	}
	head := make([]byte, 5)
	rf, err := os.Open(path)
	if err != nil {
		fail(w, 500, err)
		return
	}
	_, err = io.ReadFull(rf, head)
	rf.Close()
	if err != nil || string(head) != "%PDF-" {
		fail(w, 400, errors.New("Only PDF files are accepted"))
		return
	}
	count, err := pdfPages(ctx, path)
	if err != nil {
		fail(w, 400, err)
		return
	}
	pages, err := parsePages(o.Range, count)
	if err != nil {
		fail(w, 400, err)
		return
	}
	if len(pages)*o.Copies > maxImpressions {
		fail(w, 400, errors.New("Limit: 500 printed page sides per job"))
		return
	}
	name := filepath.Base(strings.ReplaceAll(header.Filename, "\\", "/"))
	if len(name) > 160 {
		name = name[:160]
	}
	j := &Job{ID: token(8), Name: name, Options: o, TotalPages: count, Selected: pages, path: path}
	if o.Sides != "single" && len(pages) > 1 {
		j.Front, j.Back, j.Unpaired = splitDuplex(pages)
	}
	if err := m.add(j); err != nil {
		fail(w, 429, err)
		return
	}
	keep = true
	jsonOut(w, 202, map[string]string{"id": j.ID})
}
func env(k, def string) string {
	if s := os.Getenv(k); s != "" {
		return s
	}
	return def
}
func handler(m *Manager, dir string) http.Handler {
	return handlerWithNative(m, dir, nil)
}

func handlerWithNative(m *Manager, dir string, native *nativeIPP) http.Handler {
	mux := http.NewServeMux()
	web, _ := fs.Sub(assets, "web")
	nokia, raster := m.backend.(*NokiaBackend)
	var lan netip.Prefix
	if raster {
		lan = netip.MustParsePrefix(nokia.lan)
		mux.Handle("GET /pdfjs/", http.StripPrefix("/pdfjs/", http.FileServer(http.Dir(nokia.assets))))
		if native != nil {
			mux.Handle("POST "+nativePath, native)
			mux.Handle("POST "+nativePath+"/{job}", native)
		}
		mux.HandleFunc("POST /api/raster-plan", rasterPlanHandler)
		mux.HandleFunc("POST /api/raster-jobs", func(w http.ResponseWriter, r *http.Request) { m.submitRaster(w, r, dir) })
	}
	mux.Handle("GET /", http.FileServer(http.FS(web)))
	mux.HandleFunc("GET /api/printers", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		p, err := m.backend.Printers(ctx)
		if err != nil {
			fail(w, 503, err)
			return
		}
		jsonOut(w, 200, p)
	})
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		printers, err := m.backend.Printers(ctx)
		if err != nil {
			fail(w, 503, err)
			return
		}
		cupsJobs := []string{}
		if queue, ok := m.backend.(interface {
			ActiveJobs(context.Context) ([]string, error)
		}); ok {
			cupsJobs, err = queue.ActiveJobs(ctx)
			if err != nil {
				fail(w, 503, err)
				return
			}
		}
		jobs := m.list()
		visible := jobs[:0]
		latestResult := false
		for _, job := range jobs {
			if terminal(job.Status) {
				if latestResult {
					continue
				}
				latestResult = true
			}
			visible = append(visible, job)
		}
		if raster {
			for _, job := range visible {
				if job.Status == "printing" && len(printers) != 0 {
					printers[0].State = "printing"
					break
				}
			}
		}
		jsonOut(w, 200, struct {
			Raster   bool      `json:"raster,omitempty"`
			Printers []Printer `json:"printers"`
			Jobs     []Job     `json:"jobs"`
			CUPSJobs []string  `json:"cupsJobs"`
		}{raster, printers, visible, cupsJobs})
	})
	mux.HandleFunc("GET /api/history", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		jobs := m.completedJobs()
		m.mu.Unlock()
		jsonOut(w, 200, jobs)
	})
	mux.HandleFunc("GET /api/jobs", func(w http.ResponseWriter, r *http.Request) { jsonOut(w, 200, m.list()) })
	if !raster {
		mux.HandleFunc("POST /api/jobs", func(w http.ResponseWriter, r *http.Request) { m.submit(w, r, dir) })
	}
	mux.HandleFunc("POST /api/jobs/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		if !in(r.PathValue("action"), "cancel", "continue") {
			fail(w, 404, errors.New("Unknown action"))
			return
		}
		if err := m.action(r.PathValue("id"), r.PathValue("action")); err != nil {
			fail(w, 409, err)
			return
		}
		jsonOut(w, 200, map[string]bool{"ok": true})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		scripts := "script-src 'self'"
		if raster {
			scripts += " 'wasm-unsafe-eval'"
			peer, _, _ := net.SplitHostPort(r.RemoteAddr)
			ip, err := netip.ParseAddr(peer)
			allowedHost := strings.EqualFold(r.Host, nokia.address) ||
				nokia.aliasAddress != "" && strings.EqualFold(r.Host, nokia.aliasAddress)
			if native != nil && (r.URL.Path == nativePath || strings.HasPrefix(r.URL.Path, nativePath+"/")) {
				_, port, _ := net.SplitHostPort(nokia.address)
				allowedHost = allowedHost || strings.EqualFold(r.Host, net.JoinHostPort(nativeHostname, port))
			}
			if err != nil || !lan.Contains(ip.Unmap()) || !allowedHost {
				http.Error(w, "PrintHub is available on the configured LAN address", http.StatusForbidden)
				return
			}

		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; "+scripts+"; style-src 'self'; worker-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodPost {
			origin := r.Header.Get("Origin")
			originURL, err := url.Parse(origin)
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" || (origin != "" && (err != nil || !strings.EqualFold(originURL.Host, r.Host))) {
				fail(w, 403, errors.New("Cross-origin print requests are blocked"))
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}
func main() {
	if len(os.Args) == 2 && os.Args[1] == "--self-check" {
		fmt.Println("PrintHub executable is compatible")
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--probe-lp" {
		if err := probeNokiaPrinter(); err != nil {
			log.Fatal(err)
		}
		return
	}
	addr := env("PRINTHUB_ADDR", "127.0.0.1:8088")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, err := os.MkdirTemp(env("PRINTHUB_TMP", os.TempDir()), "printhub-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	cups := &CUPSBackend{helper: env("PRINTHUB_FIRMWARE_HELPER", "/usr/local/sbin/printhub-hp1018-init")}
	var b Backend = cups
	var historyPath string
	if configDir, err := os.UserConfigDir(); err == nil {
		historyPath = filepath.Join(configDir, "printhub", "history.json")
	} else {
		log.Printf("Job history will be kept in memory: %v", err)
	}
	if os.Getenv("PRINTHUB_BACKEND") == "nokia" {
		base := env("PRINTHUB_HOME", "/flash/printhub")
		lan := env("PRINTHUB_LAN", "192.168.1.0/24")
		prefix, err := netip.ParsePrefix(lan)
		host, port, addrErr := net.SplitHostPort(addr)
		ip, ipErr := netip.ParseAddr(host)
		if err != nil || addrErr != nil || ipErr != nil || !ip.IsPrivate() || !prefix.Contains(ip) {
			log.Fatal("Nokia requires an explicit private bind address inside PRINTHUB_LAN")
		}
		var aliasAddress string
		if alias := os.Getenv("PRINTHUB_HOST_ALIAS"); alias != "" {
			dnsName := regexp.MustCompile("^([[:alnum:]]([[:alnum:]-]{0,61}[[:alnum:]])?\\.)+[[:alnum:]]([[:alnum:]-]{0,61}[[:alnum:]])?$")
			if len(alias) > 253 || !dnsName.MatchString(alias) || net.ParseIP(alias) != nil {
				log.Fatal("PRINTHUB_HOST_ALIAS must be a DNS name without a port")
			}
			aliasAddress = net.JoinHostPort(alias, port)
		}
		b = &NokiaBackend{encoder: env("PRINTHUB_ENCODER", filepath.Join(base, "current", "foo2zjs")),
			firmware: filepath.Join(base, "sihp1018.dl"), assets: env("PRINTHUB_PDFJS", filepath.Join(base, "current", "pdfjs")),
			lan: lan, address: addr, aliasAddress: aliasAddress}
		historyPath = filepath.Join(base, "state", "history.json")
	}
	m := newManager(ctx, b, historyPath)
	var native *nativeIPP
	if nokia, ok := b.(*NokiaBackend); ok && env("PRINTHUB_NATIVE_IPP", "1") == "1" {
		native = newNativeIPP(m, dir, addr)
		if err := startPrintDiscovery(ctx, nokia, native.uuid); err != nil {
			log.Printf("Native IPP discovery unavailable: %v", err)
		}
	}
	srv := &http.Server{Addr: addr, Handler: handlerWithNative(m, dir, native), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 60 * time.Second, WriteTimeout: 65 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	log.Printf("PrintHub: http://%s", addr)
	if _, err := os.Stat(cups.helper); b == cups && err != nil {
		log.Print("Automatic firmware helper not installed; existing initialized printer can still be used")
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Print(err)
		stop()
	}
	stop()
	m.wg.Wait()
}
