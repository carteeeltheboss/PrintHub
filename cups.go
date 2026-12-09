package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type CUPSBackend struct{ helper string }

func command(ctx context.Context, name string, args ...string) (string, error) {
	c := exec.CommandContext(ctx, name, args...)
	c.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	out, err := c.CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil {
		if ctx.Err() != nil {
			return s, ctx.Err()
		}
		if len(s) > 500 {
			s = s[len(s)-500:]
		}
		return s, fmt.Errorf("%s: %v: %s", name, err, s)
	}
	return s, nil
}

var pagesLine = regexp.MustCompile(`(?m)^Pages:\s+(\d+)\s*$`)

func pdfPages(ctx context.Context, path string) (int, error) {
	s, err := command(ctx, "pdfinfo", path)
	if err != nil {
		return 0, errors.New("Cannot inspect PDF. Check that it is valid, unencrypted and pdfinfo is installed")
	}
	if regexp.MustCompile(`(?m)^Encrypted:\s+yes`).MatchString(s) {
		return 0, errors.New("Encrypted PDFs are not supported")
	}
	m := pagesLine.FindStringSubmatch(s)
	if m == nil {
		return 0, errors.New("Cannot determine page count")
	}
	n, _ := strconv.Atoi(m[1])
	if n < 1 || n > maxPages {
		return 0, fmt.Errorf("PDF must contain 1-%d pages", maxPages)
	}
	return n, nil
}
func (b *CUPSBackend) Printers(ctx context.Context) ([]Printer, error) {
	s, err := command(ctx, "lpstat", "-p")
	if err != nil {
		if strings.Contains(s, "No destinations added") || strings.Contains(s, "No printers added") {
			return []Printer{}, nil
		}
		return nil, err
	}
	v, err := command(ctx, "lpstat", "-v")
	if err != nil {
		return nil, err
	}
	uris := map[string]string{}
	for _, line := range strings.Split(v, "\n") {
		if strings.HasPrefix(line, "device for ") {
			k, val, ok := strings.Cut(strings.TrimPrefix(line, "device for "), ": ")
			if ok {
				uris[k] = val
			}
		}
	}
	out := []Printer{}
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[0] != "printer" || !queueName.MatchString(f[1]) {
			continue
		}
		p := Printer{ID: f[1], Description: f[1], State: "configured"}
		switch {
		case strings.Contains(line, " disabled "):
			p.State = "disabled"
		case strings.Contains(line, " now printing "):
			p.State = "printing"
		case strings.Contains(line, " is idle"):
			p.State = "idle"
		}
		deviceURI := uris[p.ID]
		uri := strings.ToLower(deviceURI)
		p.HP1018 = strings.Contains(uri, "laserjet%201018") || strings.Contains(uri, "laserjet 1018")
		if p.HP1018 {
			p.Description = "HP LaserJet 1018"
			if device, err := url.Parse(deviceURI); err == nil && device.Scheme == "usb" {
				p.Connection = hp1018Connection("/sys/bus/usb/devices", device.Query().Get("serial"))
			}
		}
		out = append(out, p)
	}
	return out, nil
}
func hp1018Connection(root, serial string) string {
	devices, err := os.ReadDir(root)
	if err != nil {
		return "unknown"
	}
	connection := "disconnected"
	for _, device := range devices {
		path := filepath.Join(root, device.Name())
		vendor, _ := os.ReadFile(filepath.Join(path, "idVendor"))
		product, _ := os.ReadFile(filepath.Join(path, "idProduct"))
		if strings.TrimSpace(string(vendor)) != "03f0" || strings.TrimSpace(string(product)) != "4117" {
			continue
		}
		if serial == "" {
			return "connected"
		}
		actual, err := os.ReadFile(filepath.Join(path, "serial"))
		if err != nil {
			connection = "unknown"
		} else if strings.TrimSpace(string(actual)) == serial {
			return "connected"
		}
	}
	return connection
}

func (b *CUPSBackend) ActiveJobs(ctx context.Context) ([]string, error) {
	output, err := command(ctx, "lpstat", "-W", "not-completed", "-o")
	if err != nil {
		return nil, err
	}
	jobs := []string{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 {
			jobs = append(jobs, fields[0])
		}
	}
	return jobs, nil
}

func (b *CUPSBackend) Prepare(ctx context.Context, printer string) error {
	uri, err := command(ctx, "lpstat", "-v", printer)
	if err != nil {
		return err
	}
	if !strings.Contains(uri, "usb://HP/LaserJet%201018?serial=KP1G7B9") {
		return nil
	}
	if _, err := os.Stat(b.helper); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	s, err := command(ctx, "lpstat", "-o", printer)
	if err != nil {
		return err
	}
	if strings.TrimSpace(s) != "" {
		return errors.New("The printer already has CUPS jobs. Wait for them to finish before sending a PrintHub pass")
	}
	initCtx, cancel := context.WithTimeout(ctx, 70*time.Second)
	defer cancel()
	_, err = command(initCtx, "sudo", "-n", b.helper)
	if err != nil {
		return fmt.Errorf("Firmware initialization failed. Check power, USB attachment and helper installation: %w", err)
	}
	return nil
}
func pageList(p []int) string {
	a := make([]string, len(p))
	for i, v := range p {
		a[i] = strconv.Itoa(v)
	}
	return strings.Join(a, ",")
}
func lpArgs(path string, p Pass) []string {
	o := p.Options
	a := []string{"-d", o.Printer, "-n", "1", "-t", "PrintHub - " + p.Title, "-o", "media=" + o.Paper, "-o", "sides=one-sided", "-o", "number-up=1", "-o", "page-ranges=" + pageList(p.Pages)}
	order := "normal"
	if p.Reverse {
		order = "reverse"
	}
	a = append(a, "-o", "outputorder="+order)
	if o.Fit {
		a = append(a, "-o", "fit-to-page")
	}
	if o.Orientation == "portrait" {
		a = append(a, "-o", "orientation-requested=3")
	} else if o.Orientation == "landscape" {
		a = append(a, "-o", "orientation-requested=4")
	}
	if o.Quality != "default" {
		a = append(a, "-o", "Quality="+o.Quality)
	}
	if o.Resolution != "default" {
		a = append(a, "-o", "Resolution="+o.Resolution)
	}
	return append(a, "--", path)
}

var jobIDPattern = regexp.MustCompile(`request id is ([A-Za-z0-9_.-]+-[0-9]+)`)

func jobListed(output, id string) bool {
	for _, line := range strings.Split(output, "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && f[0] == id {
			return true
		}
	}
	return false
}
func (b *CUPSBackend) Print(ctx context.Context, path string, p Pass, update func(string, string)) error {
	s, err := command(ctx, "lp", lpArgs(path, p)...)
	m := jobIDPattern.FindStringSubmatch(s)
	if len(m) != 2 {
		if err != nil {
			return err
		}
		return errors.New("CUPS accepted an unexpected response; check lpstat before resubmitting to avoid duplicate pages")
	}
	id := m[1]
	cancelJob := func() {
		cc, stop := context.WithTimeout(context.Background(), 8*time.Second)
		defer stop()
		_, _ = command(cc, "cancel", id)
	}
	if err != nil {
		cancelJob()
		return err
	}
	update(id, p.Title+" - sent to CUPS")
	ticker := time.NewTicker(1200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			cancelJob()
			return ctx.Err()
		case <-ticker.C:
			checkCtx, stop := context.WithTimeout(ctx, 8*time.Second)
			state, ippErr := ippJobState(checkCtx, id)
			stop()
			if ippErr == nil {
				switch state {
				case 9:
					return nil
				case 7:
					return errors.New("CUPS reported cancellation")
				case 8:
					return errors.New("CUPS aborted the job; check the printer and CUPS error log")
				case 4:
					update(id, p.Title+" - held in CUPS; check the printer")
				case 6:
					update(id, p.Title+" - printer stopped; check USB, paper and toner")
				case 3, 5:
					update(id, p.Title+" - processing")
				default:
					update(id, p.Title+" - waiting for CUPS")
				}
				continue
			}
			cc, stop := context.WithTimeout(ctx, 8*time.Second)
			active, e1 := command(cc, "lpstat", "-W", "not-completed", "-o", p.Options.Printer)
			completed, e2 := command(cc, "lpstat", "-W", "completed", "-o", p.Options.Printer)
			stop()
			if e1 == nil && !jobListed(active, id) {
				if e2 == nil && jobListed(completed, id) {
					update(id, p.Title+" - left CUPS queue; inspect physical output")
					return nil
				}
				return errors.New("CUPS job disappeared and its result could not be verified; inspect the printer before retrying")
			}
		}
	}
}

// Minimal IPP Get-Job-Attributes request to the local CUPS server. No remote access.
func ippAttr(b *bytes.Buffer, tag byte, name, val string) {
	b.WriteByte(tag)
	_ = binary.Write(b, binary.BigEndian, uint16(len(name)))
	b.WriteString(name)
	_ = binary.Write(b, binary.BigEndian, uint16(len(val)))
	b.WriteString(val)
}
func ippJobState(ctx context.Context, id string) (int, error) {
	i := strings.LastIndex(id, "-")
	if i < 0 {
		return 0, errors.New("invalid job id")
	}
	num, err := strconv.Atoi(id[i+1:])
	if err != nil || num < 1 {
		return 0, errors.New("invalid job number")
	}
	path := "/jobs/" + strconv.Itoa(num)
	b := new(bytes.Buffer)
	b.Write([]byte{1, 1, 0, 9, 0, 0, 0, 1, 1})
	ippAttr(b, 0x47, "attributes-charset", "utf-8")
	ippAttr(b, 0x48, "attributes-natural-language", "en")
	ippAttr(b, 0x45, "job-uri", "ipp://localhost"+path)
	ippAttr(b, 0x42, "requesting-user-name", env("USER", "printhub"))
	ippAttr(b, 0x44, "requested-attributes", "job-state")
	b.WriteByte(3)
	transport := &http.Transport{Proxy: nil}
	if _, err := os.Stat("/run/cups/cups.sock"); err == nil {
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", "/run/cups/cups.sock")
		}
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	req, err := http.NewRequestWithContext(ctx, "POST", "http://localhost:631"+path, b)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/ipp")
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return 0, errors.New("IPP HTTP error")
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 65536))
	if err != nil {
		return 0, err
	}
	return decodeIPPState(raw)
}
func decodeIPPState(raw []byte) (int, error) {
	if len(raw) < 9 || binary.BigEndian.Uint16(raw[2:4]) >= 0x100 {
		return 0, errors.New("IPP response error")
	}
	i := 8
	name := ""
	for i < len(raw) {
		tag := raw[i]
		i++
		if tag == 3 {
			break
		}
		if tag <= 0x0f {
			continue
		}
		if i+2 > len(raw) {
			break
		}
		nl := int(binary.BigEndian.Uint16(raw[i : i+2]))
		i += 2
		if i+nl+2 > len(raw) {
			break
		}
		if nl > 0 {
			name = string(raw[i : i+nl])
		}
		i += nl
		vl := int(binary.BigEndian.Uint16(raw[i : i+2]))
		i += 2
		if i+vl > len(raw) {
			break
		}
		if name == "job-state" && tag == 0x23 && vl == 4 {
			return int(binary.BigEndian.Uint32(raw[i : i+4])), nil
		}
		i += vl
	}
	return 0, errors.New("IPP job-state missing")
}
