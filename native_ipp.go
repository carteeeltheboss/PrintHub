package main

import (
	"bufio"
	"crypto/sha256"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/OpenPrinting/goipp"
)

const nativePath = "/ipp/print"
const nativeName = "PrintHub HP LaserJet 1018"
const nativeHostname = "printhub-nokia.local"

type nativePaper struct {
	key, name string
	x, y      int
}

var nativePapers = []nativePaper{
	{"iso_a4_210x297mm", "A4", 21000, 29700},
	{"na_letter_8.5x11in", "Letter", 21590, 27940},
	{"iso_a5_148x210mm", "A5", 14800, 21000},
	{"na_legal_8.5x14in", "Legal", 21590, 35560},
}

type nativePending struct {
	id         int
	peer, name string
	options    Options
	expires    time.Time
}

type nativeIPP struct {
	m              *Manager
	dir, uri, uuid string
	mu             sync.Mutex
	nextID         int
	pending        nativePending
}

func newNativeIPP(m *Manager, dir, address string) *nativeIPP {
	h := sha256.Sum256([]byte("PrintHub HP1018 " + address))
	h[6] = h[6]&15 | 64
	h[8] = h[8]&63 | 128
	n := &nativeIPP{m: m, dir: dir, uri: "ipp://" + address + nativePath, uuid: fmt.Sprintf("%x-%x-%x-%x-%x", h[:4], h[4:6], h[6:8], h[8:10], h[10:16]), nextID: int(time.Now().Unix() % 1000000000)}
	for _, job := range m.list() {
		n.nextID = max(n.nextID, job.NativeID)
	}
	return n
}

func ippText(name string, tag goipp.Tag, values ...string) goipp.Attribute {
	var a goipp.Attribute
	a.Name = name
	for _, v := range values {
		a.Values.Add(tag, goipp.String(v))
	}
	return a
}
func ippValue(name string, tag goipp.Tag, v goipp.Value) goipp.Attribute {
	return goipp.MakeAttribute(name, tag, v)
}
func ippInt(name string, tag goipp.Tag, v int) goipp.Attribute {
	return ippValue(name, tag, goipp.Integer(v))
}
func ippValues(attrs goipp.Attributes, name string) goipp.Values {
	for _, a := range attrs {
		if a.Name == name {
			return a.Values
		}
	}
	return nil
}
func ippString(attrs goipp.Attributes, name string) string {
	values := ippValues(attrs, name)
	if len(values) == 0 {
		return ""
	}
	return values[0].V.String()
}
func ippNumber(attrs goipp.Attributes, name string, def int) int {
	if values := ippValues(attrs, name); len(values) > 0 {
		if n, ok := values[0].V.(goipp.Integer); ok {
			return int(n)
		}
	}
	return def
}

func ippPaperCollection(p nativePaper) goipp.Collection {
	size := goipp.Collection{ippInt("x-dimension", goipp.TagInteger, p.x), ippInt("y-dimension", goipp.TagInteger, p.y)}
	return goipp.Collection{
		ippValue("media-size", goipp.TagBeginCollection, size),
		ippText("media-size-name", goipp.TagKeyword, p.key),
		ippInt("media-top-margin", goipp.TagInteger, 406),
		ippInt("media-bottom-margin", goipp.TagInteger, 406),
		ippInt("media-left-margin", goipp.TagInteger, 406),
		ippInt("media-right-margin", goipp.TagInteger, 406),
	}
}

func (n *nativeIPP) printerAttributes(r *http.Request) goipp.Attributes {
	a := goipp.Attributes{
		ippText("printer-name", goipp.TagName, nativeName),
		ippText("printer-info", goipp.TagText, nativeName),
		ippText("printer-location", goipp.TagText, "Local network"),
		ippText("printer-make-and-model", goipp.TagText, "HP LaserJet 1018 via PrintHub"),
		ippText("printer-uri-supported", goipp.TagURI, n.uri),
		ippText("printer-more-info", goipp.TagURI, "http://"+r.Host+"/"),
		ippText("printer-uuid", goipp.TagURI, "urn:uuid:"+n.uuid),
		ippText("printer-device-id", goipp.TagText, "MFG:HP;MDL:LaserJet 1018;CMD:URF,PWGRaster;CLS:PRINTER;"),
		ippText("uri-authentication-supported", goipp.TagKeyword, "none"),
		ippText("uri-security-supported", goipp.TagKeyword, "none"),
		ippText("ipp-versions-supported", goipp.TagKeyword, "1.0", "1.1", "2.0"),
		ippText("ipp-features-supported", goipp.TagKeyword, "ipp-everywhere"),
		ippText("charset-configured", goipp.TagCharset, "utf-8"),
		ippText("charset-supported", goipp.TagCharset, "utf-8", "us-ascii"),
		ippText("natural-language-configured", goipp.TagLanguage, "en"),
		ippText("generated-natural-language-supported", goipp.TagLanguage, "en"),
		ippText("document-format-default", goipp.TagMimeType, "application/octet-stream"),
		ippText("document-format-supported", goipp.TagMimeType, urfFormat, pwgFormat, "application/octet-stream"),
		ippText("compression-supported", goipp.TagKeyword, "none"),
		ippText("pdl-override-supported", goipp.TagKeyword, "not-attempted"),
		ippText("printer-get-attributes-supported", goipp.TagKeyword, "document-format"),
		ippText("job-creation-attributes-supported", goipp.TagKeyword, "copies", "media", "media-col", "sides", "print-quality", "orientation-requested"),
		ippText("multiple-document-handling-default", goipp.TagKeyword, "single-document"),
		ippText("multiple-document-handling-supported", goipp.TagKeyword, "single-document"),
		ippText("urf-supported", goipp.TagKeyword, "V1.4", "W8", "SRGB24", "RS300", "CP1", "PQ3-4-5"),
		ippText("pwg-raster-document-type-supported", goipp.TagKeyword, "sgray_8", "black_1", "srgb_8"),
		ippText("pwg-raster-document-sheet-back", goipp.TagKeyword, "normal"),
		ippText("sides-supported", goipp.TagKeyword, "one-sided"),
		ippText("sides-default", goipp.TagKeyword, "one-sided"),
		ippText("print-color-mode-supported", goipp.TagKeyword, "monochrome"),
		ippText("print-color-mode-default", goipp.TagKeyword, "monochrome"),
		ippValue("color-supported", goipp.TagBoolean, goipp.Boolean(false)),
		ippValue("multiple-document-jobs-supported", goipp.TagBoolean, goipp.Boolean(false)),
		ippText("media-default", goipp.TagKeyword, nativePapers[0].key),
		ippText("media-ready", goipp.TagKeyword, nativePapers[0].key),
		ippText("media-col-supported", goipp.TagKeyword, "media-size", "media-size-name", "media-top-margin", "media-bottom-margin", "media-left-margin", "media-right-margin"),
		ippValue("media-col-default", goipp.TagBeginCollection, ippPaperCollection(nativePapers[0])),
		ippValue("media-col-ready", goipp.TagBeginCollection, ippPaperCollection(nativePapers[0])),
		ippValue("copies-supported", goipp.TagRange, goipp.Range{Lower: 1, Upper: 20}),
		ippInt("copies-default", goipp.TagInteger, 1),
		ippInt("print-quality-default", goipp.TagEnum, 4),
		ippValue("page-ranges-supported", goipp.TagBoolean, goipp.Boolean(false)),
		ippInt("orientation-requested-default", goipp.TagEnum, 3),
		ippInt("pages-per-minute", goipp.TagInteger, 12),
		ippInt("printer-up-time", goipp.TagInteger, int(time.Since(nativeStarted).Seconds())+1),
		ippValue("printer-is-accepting-jobs", goipp.TagBoolean, goipp.Boolean(true)),
	}
	res := goipp.Resolution{Xres: 300, Yres: 300, Units: goipp.UnitsDpi}
	for _, name := range []string{"printer-resolution-supported", "printer-resolution-default", "pwg-raster-document-resolution-supported"} {
		a.Add(ippValue(name, goipp.TagResolution, res))
	}
	media := goipp.Attribute{Name: "media-supported"}
	database := goipp.Attribute{Name: "media-col-database"}
	sizes := goipp.Attribute{Name: "media-size-supported"}
	for _, p := range nativePapers {
		media.Values.Add(goipp.TagKeyword, goipp.String(p.key))
		database.Values.Add(goipp.TagBeginCollection, ippPaperCollection(p))
		sizes.Values.Add(goipp.TagBeginCollection, goipp.Collection{ippInt("x-dimension", goipp.TagInteger, p.x), ippInt("y-dimension", goipp.TagInteger, p.y)})
	}
	a = append(a, media, database, sizes)
	for _, side := range []string{"top", "bottom", "left", "right"} {
		a.Add(ippInt("media-"+side+"-margin-supported", goipp.TagInteger, 406))
	}
	operations := goipp.Attribute{Name: "operations-supported"}
	for _, op := range []goipp.Op{goipp.OpPrintJob, goipp.OpValidateJob, goipp.OpCreateJob, goipp.OpSendDocument, goipp.OpCancelJob, goipp.OpGetJobAttributes, goipp.OpGetJobs, goipp.OpGetPrinterAttributes} {
		operations.Values.Add(goipp.TagEnum, goipp.Integer(op))
	}
	a.Add(operations)
	for name, values := range map[string][]int{"print-quality-supported": {3, 4, 5}, "orientation-requested-supported": {3, 4, 5, 6}} {
		attr := goipp.Attribute{Name: name}
		for _, val := range values {
			attr.Values.Add(goipp.TagEnum, goipp.Integer(val))
		}
		a.Add(attr)
	}
	state, count, reason := 3, 0, "none"
	for _, job := range n.m.list() {
		if !terminal(job.Status) {
			state = 4
			count++
		}
	}
	if p, _ := n.m.backend.Printers(r.Context()); len(p) == 0 || p[0].Connection == "disconnected" {
		state, reason = 5, "connecting-to-device"
	}
	a.Add(ippInt("printer-state", goipp.TagEnum, state))
	a.Add(ippText("printer-state-reasons", goipp.TagKeyword, reason))
	a.Add(ippInt("queued-job-count", goipp.TagInteger, count))
	return a
}

func selectPrinterAttributes(attrs goipp.Attributes, requested goipp.Values) goipp.Attributes {
	names := map[string]bool{}
	for _, value := range requested {
		names[value.V.String()] = true
	}
	var response goipp.Attributes
	for _, attr := range attrs {
		if names[attr.Name] {
			response = append(response, attr)
			continue
		}
		if attr.Name == "media-col-database" {
			continue
		}
		if len(names) == 0 || names["all"] {
			response = append(response, attr)
			continue
		}
		isTemplate := false
		for _, prefix := range []string{"copies-", "media-", "sides-", "orientation-requested-", "print-color-mode-", "print-quality-", "printer-resolution-", "multiple-document-handling-", "page-ranges-"} {
			if strings.HasPrefix(attr.Name, prefix) {
				isTemplate = true
				break
			}
		}
		if isTemplate && names["job-template"] || !isTemplate && names["printer-description"] {
			response = append(response, attr)
		}
	}
	return response
}

var nativeStarted = time.Now()

func nativeJobOptions(req *goipp.Message) (Options, error) {
	attrs := req.Job
	o := Options{Printer: "HP1018", Copies: ippNumber(attrs, "copies", 1), Sides: "single", Orientation: "auto", BackOrder: "normal", Fit: true, Quality: "normal", Resolution: "600x600dpi"}
	if sides := ippString(attrs, "sides"); sides != "" && sides != "one-sided" {
		return o, fmt.Errorf("native queue supports one-sided printing")
	}
	if o.Copies < 1 || o.Copies > 20 {
		return o, fmt.Errorf("copies must be between 1 and 20")
	}
	if ippNumber(attrs, "print-quality", 4) == 3 {
		o.Quality = "draft"
	}
	media := ippString(attrs, "media")
	var x, y int
	if cols := ippValues(attrs, "media-col"); len(cols) > 0 {
		if col, ok := cols[0].V.(goipp.Collection); ok {
			fields := goipp.Attributes(col)
			if name := ippString(fields, "media-size-name"); name != "" {
				media = name
			}
			if sz := ippValues(fields, "media-size"); len(sz) > 0 {
				if size, ok := sz[0].V.(goipp.Collection); ok {
					x, y = ippNumber(goipp.Attributes(size), "x-dimension", 0), ippNumber(goipp.Attributes(size), "y-dimension", 0)
				}
			}
		}
	}
	for _, p := range nativePapers {
		if p.key == media || x == p.x && y == p.y {
			o.Paper = p.name
			break
		}
	}
	if o.Paper == "" && (media != "" || x != 0 || y != 0) {
		return o, fmt.Errorf("unsupported paper size")
	}
	return o, nil
}

func (n *nativeIPP) jobAttrs(id, state int, name, reason string) goipp.Attributes {
	return goipp.Attributes{
		ippInt("job-id", goipp.TagInteger, id),
		ippText("job-uri", goipp.TagURI, n.uri+"/"+strconv.Itoa(id)),
		ippText("job-printer-uri", goipp.TagURI, n.uri),
		ippText("job-name", goipp.TagName, name),
		ippInt("job-state", goipp.TagEnum, state),
		ippText("job-state-reasons", goipp.TagKeyword, reason),
	}
}

func nativeJobState(status string) (int, string) {
	switch status {
	case "finished":
		return 9, "job-completed-successfully"
	case "failed":
		return 8, "aborted-by-system"
	case "cancelled":
		return 7, "job-canceled-by-user"
	case "printing", "preparing", "cancelling":
		return 5, "job-printing"
	}
	return 3, "none"
}

func (n *nativeIPP) responseJobs(req *goipp.Message) ([]goipp.Group, goipp.Status) {
	id := ippNumber(req.Operation, "job-id", 0)
	if id == 0 {
		_, last, _ := strings.Cut(ippString(req.Operation, "job-uri"), nativePath+"/")
		id, _ = strconv.Atoi(last)
	}
	one := goipp.Op(req.Code) == goipp.OpGetJobAttributes
	which := ippString(req.Operation, "which-jobs")
	var result []goipp.Group
	n.mu.Lock()
	pending := n.pending
	n.mu.Unlock()
	if pending.id != 0 && time.Now().Before(pending.expires) && (one && id == pending.id || !one && which != "completed") {
		result = append(result, goipp.Group{Tag: goipp.TagJobGroup, Attrs: n.jobAttrs(pending.id, 4, pending.name, "job-data-insufficient")})
	}
	for _, j := range n.m.list() {
		if j.NativeID == 0 || one && j.NativeID != id {
			continue
		}
		if !one && (which == "completed" && !terminal(j.Status) || (which == "" || which == "not-completed") && terminal(j.Status)) {
			continue
		}
		state, reason := nativeJobState(j.Status)
		result = append(result, goipp.Group{Tag: goipp.TagJobGroup, Attrs: n.jobAttrs(j.NativeID, state, j.Name, reason)})
	}
	if one && len(result) == 0 {
		return nil, goipp.StatusErrorNotFound
	}
	return result, goipp.StatusOk
}

func (n *nativeIPP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || t != "application/ipp" {
		http.Error(w, "Expected application/ipp", http.StatusUnsupportedMediaType)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRasterUpload+65536)
	reader := bufio.NewReader(r.Body)
	var req goipp.Message
	if err := req.Decode(io.LimitReader(reader, 65536)); err != nil {
		http.Error(w, "Invalid IPP header", http.StatusBadRequest)
		return
	}
	resp := goipp.NewResponse(req.Version, goipp.StatusOk, req.RequestID)
	resp.Operation = goipp.Attributes{ippText("attributes-charset", goipp.TagCharset, "utf-8"), ippText("attributes-natural-language", goipp.TagLanguage, "en")}
	code, message, groups := n.handle(r, &req, reader)
	resp.Code = goipp.Code(code)
	if message != "" {
		resp.Operation.Add(ippText("status-message", goipp.TagText, message))
	}
	resp.Groups = append(goipp.Groups{{Tag: goipp.TagOperationGroup, Attrs: resp.Operation}}, groups...)
	w.Header().Set("Content-Type", "application/ipp")
	if err := resp.Encode(w); err != nil {
		return
	}
}

func (n *nativeIPP) handle(r *http.Request, req *goipp.Message, reader *bufio.Reader) (goipp.Status, string, []goipp.Group) {
	op := goipp.Op(req.Code)
	peer, _, _ := net.SplitHostPort(r.RemoteAddr)
	format := ippString(req.Operation, "document-format")
	if op == goipp.OpPrintJob || op == goipp.OpValidateJob || op == goipp.OpSendDocument {
		if format != "" && format != "application/octet-stream" && format != urfFormat && format != pwgFormat {
			return goipp.StatusErrorDocumentFormatNotSupported, "Use Apple Raster or PWG Raster", nil
		}
		if encoding := ippString(req.Operation, "compression"); encoding != "" && encoding != "none" {
			return goipp.StatusErrorCompressionNotSupported, "IPP compression is unsupported", nil
		}
	}
	jobID := ippNumber(req.Operation, "job-id", 0)
	if jobID == 0 {
		_, last, _ := strings.Cut(ippString(req.Operation, "job-uri"), nativePath+"/")
		jobID, _ = strconv.Atoi(last)
	}
	switch op {
	case goipp.OpGetPrinterAttributes:
		attrs := selectPrinterAttributes(n.printerAttributes(r), ippValues(req.Operation, "requested-attributes"))
		if len(attrs) == 0 {
			return goipp.StatusOk, "", nil
		}
		return goipp.StatusOk, "", []goipp.Group{{Tag: goipp.TagPrinterGroup, Attrs: attrs}}
	case goipp.OpGetJobAttributes, goipp.OpGetJobs:
		groups, code := n.responseJobs(req)
		return code, "", groups
	case goipp.OpCancelJob:
		n.mu.Lock()
		found := jobID != 0 && n.pending.id == jobID && n.pending.peer == peer
		if found {
			n.pending = nativePending{}
		}
		n.mu.Unlock()
		if found {
			return goipp.StatusOk, "", nil
		}
		for _, j := range n.m.list() {
			if jobID != 0 && j.NativeID == jobID {
				if err := n.m.action(j.ID, "cancel"); err != nil {
					return goipp.StatusErrorNotPossible, err.Error(), nil
				}
				return goipp.StatusOk, "", nil
			}
		}
		return goipp.StatusErrorNotFound, "Job not found", nil
	case goipp.OpPrintJob, goipp.OpCreateJob, goipp.OpValidateJob, goipp.OpSendDocument:
	default:
		return goipp.StatusErrorOperationNotSupported, "Operation unsupported", nil
	}

	var plan nativePending
	if op == goipp.OpSendDocument {
		n.mu.Lock()
		plan = n.pending
		allowed := jobID != 0 && plan.id == jobID && plan.peer == peer && time.Now().Before(plan.expires)
		n.mu.Unlock()
		if !allowed {
			return goipp.StatusErrorNotFound, "Pending job not found", nil
		}
		if values := ippValues(req.Operation, "last-document"); len(values) > 0 && values[0].V == goipp.Boolean(false) {
			return goipp.StatusErrorNotPossible, "Use one document per job", nil
		}
	} else {
		opts, err := nativeJobOptions(req)
		if err != nil {
			return goipp.StatusErrorAttributesOrValues, err.Error(), nil
		}
		if op == goipp.OpValidateJob {
			return goipp.StatusOk, "", nil
		}
		name := strings.TrimSpace(filepath.Base(strings.ReplaceAll(ippString(req.Operation, "job-name"), "\\", "/")))
		if name == "." || name == "" || name == "/" {
			name = "Native print job"
		}
		if len(name) > 160 {
			name = name[:160]
		}
		n.mu.Lock()
		if op == goipp.OpCreateJob && n.pending.id != 0 && time.Now().Before(n.pending.expires) {
			n.mu.Unlock()
			return goipp.StatusErrorBusy, "Another job is waiting for document data", nil
		}
		n.nextID++
		plan = nativePending{id: n.nextID, peer: peer, name: name, options: opts, expires: time.Now().Add(2 * time.Minute)}
		if op == goipp.OpCreateJob {
			n.pending = plan
		}
		n.mu.Unlock()
		if op == goipp.OpCreateJob {
			return goipp.StatusOk, "", []goipp.Group{{Tag: goipp.TagJobGroup, Attrs: n.jobAttrs(plan.id, 4, name, "job-data-insufficient")}}
		}
	}
	select {
	case n.m.uploads <- struct{}{}:
		defer func() { <-n.m.uploads }()
	default:
		return goipp.StatusErrorBusy, "Another upload is in progress", nil
	}
	for _, j := range n.m.list() {
		if !terminal(j.Status) {
			return goipp.StatusErrorBusy, "Wait for the current job to finish", nil
		}
	}
	if op == goipp.OpSendDocument {
		n.mu.Lock()
		if n.pending.id != plan.id {
			n.mu.Unlock()
			return goipp.StatusErrorNotFound, "Pending job not found", nil
		}
		n.pending = nativePending{}
		n.mu.Unlock()
	}
	path, err := os.MkdirTemp(n.dir, "native-")
	if err != nil {
		return goipp.StatusErrorInternal, "Cannot create the native spool", nil
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(path)
		}
	}()
	pages, err := receiveNativeRaster(r.Context(), reader, path, format, &plan.options)
	if err != nil {
		return goipp.StatusErrorDocumentFormatError, err.Error(), nil
	}
	job := &Job{ID: token(8), NativeID: plan.id, Name: plan.name, Options: plan.options, TotalPages: len(pages), Selected: pages, path: path}
	if err := n.m.add(job); err != nil {
		return goipp.StatusErrorBusy, err.Error(), nil
	}
	keep = true
	return goipp.StatusOk, "", []goipp.Group{{Tag: goipp.TagJobGroup, Attrs: n.jobAttrs(plan.id, 3, plan.name, "none")}}
}
