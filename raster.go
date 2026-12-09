package main

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const maxRasterUpload = 24 << 20

type rasterMetadata struct {
	Name       string
	TotalPages int
	Options    Options
}

type rasterPlan struct {
	Pages    []int
	Layout   rasterLayout
	MaxBytes int
}

func planRaster(meta rasterMetadata) (rasterPlan, error) {
	if err := meta.Options.validate(); err != nil {
		return rasterPlan{}, err
	}
	if !in(meta.Options.RenderDetail, "", "quick", "fast", "full") {
		return rasterPlan{}, errors.New("invalid rendering detail")
	}
	if meta.Options.Printer != "HP1018" {
		return rasterPlan{}, errors.New("select the HP1018 printer")
	}
	pages, err := parsePages(meta.Options.Range, meta.TotalPages)
	if err != nil {
		return rasterPlan{}, err
	}
	if len(pages)*meta.Options.Copies > maxImpressions {
		return rasterPlan{}, errors.New("limit: 500 printed page sides per job")
	}
	return rasterPlan{pages, layoutFor(meta.Options), maxRasterUpload}, nil
}

func rasterPlanHandler(w http.ResponseWriter, r *http.Request) {
	var meta rasterMetadata
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil || json.Unmarshal(data, &meta) != nil {
		fail(w, 400, errors.New("invalid raster metadata"))
		return
	}
	plan, err := planRaster(meta)
	if err != nil {
		fail(w, 400, err)
		return
	}
	jsonOut(w, 200, plan)
}

func storeRaster(path string, source io.Reader, expected int64) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	r, err := gzip.NewReader(io.TeeReader(source, file))
	if err != nil {
		return err
	}
	defer r.Close()
	count, err := io.Copy(io.Discard, io.LimitReader(r, expected+1))
	if err != nil {
		return err
	}
	if count != expected {
		return errors.New("unexpected raster dimensions")
	}
	return file.Close()
}

func (m *Manager) submitRaster(w http.ResponseWriter, r *http.Request, root string) {
	select {
	case m.uploads <- struct{}{}:
		defer func() { <-m.uploads }()
	default:
		fail(w, 429, errors.New("another upload is in progress"))
		return
	}
	m.mu.Lock()
	busy := false
	for _, job := range m.jobs {
		if !terminal(job.Status) {
			busy = true
			break
		}
	}
	m.mu.Unlock()
	if busy {
		fail(w, 409, errors.New("wait for the current job to end"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRasterUpload)
	multipart, err := r.MultipartReader()
	if err != nil {
		fail(w, 400, errors.New("invalid raster upload"))
		return
	}
	part, err := multipart.NextPart()
	if err != nil || part.FormName() != "metadata" {
		fail(w, 400, errors.New("raster metadata must come first"))
		return
	}
	data, err := io.ReadAll(io.LimitReader(part, 4097))
	var meta rasterMetadata
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &meta) != nil {
		fail(w, 400, errors.New("invalid raster metadata"))
		return
	}
	plan, err := planRaster(meta)
	if err != nil {
		fail(w, 400, err)
		return
	}
	path, err := os.MkdirTemp(root, "raster-")
	if err != nil {
		fail(w, 500, errors.New("cannot create job spool"))
		return
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(path)
		}
	}()
	for _, page := range plan.Pages {
		part, err := multipart.NextPart()
		if err != nil || part.FormName() != strconv.Itoa(page) {
			fail(w, 400, fmt.Errorf("expected raster for page %d", page))
			return
		}
		if err := storeRaster(filepath.Join(path, strconv.Itoa(page)+".gz"), part, plan.Layout.pageBytes()); err != nil {
			fail(w, 400, fmt.Errorf("invalid raster for page %d: %w", page, err))
			return
		}
	}
	if _, err := multipart.NextPart(); err != io.EOF {
		fail(w, 400, errors.New("unexpected raster data or upload exceeds 24 MiB"))
		return
	}
	name := filepath.Base(strings.ReplaceAll(meta.Name, "\\", "/"))
	if name == "." || name == "/" {
		name = "Document.pdf"
	}
	if len(name) > 160 {
		name = name[:160]
	}
	j := &Job{ID: token(8), Name: name, Options: meta.Options, TotalPages: meta.TotalPages, Selected: plan.Pages, path: path}
	if j.Options.Sides != "single" && len(j.Selected) > 1 {
		j.Front, j.Back, j.Unpaired = splitDuplex(j.Selected)
	}
	if err := m.add(j); err != nil {
		fail(w, 429, err)
		return
	}
	keep = true
	jsonOut(w, http.StatusAccepted, map[string]string{"id": j.ID})
}
