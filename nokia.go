package main

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

type NokiaBackend struct {
	encoder, firmware, assets, lan string
	address, aliasAddress          string
}

type rasterLayout struct {
	Width  int
	Height int
	XDPI   int
	ClipX  int
	Code   int
}

func layoutFor(o Options) rasterLayout {
	sizes := map[string][3]int{
		"A4": {9920, 7016, 9}, "A5": {6992, 4960, 11},
		"Letter": {10200, 6600, 1}, "Legal": {10200, 8400, 5},
	}
	size := sizes[o.Paper]
	width, dpi, clip := size[0], 1200, 192
	if o.Resolution == "600x600dpi" {
		width, dpi, clip = width/2, 600, 96
	}
	return rasterLayout{width, size[1], dpi, clip, size[2]}
}

func (l rasterLayout) pageBytes() int64 { return int64((l.Width+7)/8) * int64(l.Height) }

func (b *NokiaBackend) Printers(ctx context.Context) ([]Printer, error) {
	connection := hp1018Connection("/sys/bus/usb/devices", "")
	state := "idle"
	if stat, err := os.Stat("/dev/lp0"); err != nil || stat.Mode()&os.ModeCharDevice == 0 {
		connection, state = "disconnected", "unavailable"
	}
	return []Printer{{ID: "HP1018", Description: "HP LaserJet 1018", State: state, HP1018: true, Connection: connection}}, nil
}

func usbIoctl(file *os.File, request uintptr, data unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, file.Fd(), request, uintptr(data))
	runtime.KeepAlive(file)
	if errno != 0 {
		return errno
	}
	return nil
}

// Run in a child so an unresponsive USB control transfer can be timed out.
func probeNokiaPrinter() error {
	dev, err := os.OpenFile("/dev/lp0", os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer dev.Close()
	read := uintptr(0x80000000)
	if runtime.GOARCH == "mipsle" || runtime.GOARCH == "mips" {
		read = 0x40000000
	}
	var ids [2]uint32
	if err := usbIoctl(dev, read|0x85006, unsafe.Pointer(&ids[0])); err != nil {
		return fmt.Errorf("USB printer identity: %w", err)
	}
	if ids != [2]uint32{0x03f0, 0x4117} {
		return fmt.Errorf("/dev/lp0 is USB %04x:%04x, expected HP1018", ids[0], ids[1])
	}
	var id [1024]byte
	if err := usbIoctl(dev, read|0x4005001, unsafe.Pointer(&id[0])); err != nil {
		return fmt.Errorf("USB printer device ID: %w", err)
	}
	n := int(id[0])<<8 | int(id[1])
	if n < 2 || n > len(id) {
		return errors.New("invalid USB printer device ID")
	}
	deviceID := string(id[2:n])
	var status uint32
	// The HP1018 enumerates before its firmware can answer LPGETSTATUS.
	if strings.Contains(deviceID, "FWVER:") {
		if err := usbIoctl(dev, 0x060b, unsafe.Pointer(&status)); err != nil {
			return fmt.Errorf("USB printer status: %w", err)
		}
	}
	fmt.Printf("%d\n%s\n", status, deviceID)
	return nil
}

func nokiaStatus(ctx context.Context) (bool, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	self, err := os.Executable()
	if err != nil {
		return false, false, err
	}
	out, err := command(ctx, self, "--probe-lp")
	if err != nil {
		return false, false, err
	}
	raw, id, _ := strings.Cut(out, "\n")
	state, err := strconv.Atoi(raw)
	if err != nil {
		return false, false, errors.New("invalid USB printer status")
	}
	return strings.Contains(id, "FWVER:"), state&0x38 == 0x18, nil
}

func waitNokiaStatus(ctx context.Context, requireReady bool) (initialized, ready bool, err error) {
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return false, false, ctx.Err()
			case <-timer.C:
			}
		}
		initialized, ready, err = nokiaStatus(ctx)
		if err == nil && (!requireReady || initialized && ready) {
			break
		}
	}
	return initialized, ready, err
}

func deviceWriter(ctx context.Context, input *os.File) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "sh", "-c", "exec cat > /dev/lp0")
	cmd.Stdin = input
	return cmd
}

func (b *NokiaBackend) Prepare(ctx context.Context, printer string) error {
	initialized, ready, err := waitNokiaStatus(ctx, false)
	if err != nil {
		return err
	}
	if !initialized {
		fw, err := os.Open(b.firmware)
		if err != nil {
			return fmt.Errorf("open HP1018 firmware: %w", err)
		}
		defer fw.Close()
		info, err := fw.Stat()
		if err != nil {
			return err
		}
		if info.Size() != 129143 {
			return errors.New("unexpected HP1018 firmware size")
		}
		writeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		out, err := deviceWriter(writeCtx, fw).CombinedOutput()
		cancel()
		if err != nil {
			return fmt.Errorf("write HP1018 firmware: %w: %s", err, out)
		}
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
		initialized, ready, err = waitNokiaStatus(ctx, true)
		if err != nil {
			return err
		}
	}
	if !initialized {
		return errors.New("HP1018 firmware version was not reported")
	}
	if !ready {
		return errors.New("HP1018 is not ready. Check power, paper, and printer lights")
	}
	return nil
}

func writePBM(w io.Writer, dir string, pages []int, layout rasterLayout) error {
	for _, page := range pages {
		if _, err := fmt.Fprintf(w, "P4\n%d %d\n", layout.Width, layout.Height); err != nil {
			return err
		}
		f, err := os.Open(filepath.Join(dir, strconv.Itoa(page)+".gz"))
		if err != nil {
			return err
		}
		r, err := gzip.NewReader(f)
		if err == nil {
			_, err = io.CopyN(w, r, layout.pageBytes())
			r.Close()
		}
		f.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (b *NokiaBackend) Print(ctx context.Context, path string, p Pass, update func(string, string)) error {
	layout := layoutFor(p.Options)
	pages := slices.Clone(p.Pages)
	if p.Reverse {
		slices.Reverse(pages)
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second+20*time.Second*time.Duration(len(pages)))
	defer cancel()
	rx := strconv.Itoa(layout.XDPI)
	clip := strconv.Itoa(layout.ClipX) + "x96"
	args := []string{"-z1", "-P", "-L0", "-p" + strconv.Itoa(layout.Code),
		"-r" + rx + "x600", fmt.Sprintf("-g%dx%d", layout.Width, layout.Height), "-u" + clip, "-l" + clip, "-n1", "-d1", "-m1", "-s7"}
	if p.Options.Quality == "draft" {
		args = append(args, "-t")
	}
	inputReader, inputWriter, err := os.Pipe()
	if err != nil {
		return err
	}
	defer inputReader.Close()
	defer inputWriter.Close()
	outputReader, outputWriter, err := os.Pipe()
	if err != nil {
		return err
	}
	defer outputReader.Close()
	defer outputWriter.Close()
	encoder := exec.CommandContext(ctx, b.encoder, args...)
	encoder.Stdin, encoder.Stdout, encoder.Stderr = inputReader, outputWriter, os.Stderr
	writer := deviceWriter(ctx, outputReader)
	writer.Stderr = os.Stderr
	if err := encoder.Start(); err != nil {
		return err
	}
	inputReader.Close()
	outputWriter.Close()
	if err := writer.Start(); err != nil {
		cancel()
		_ = encoder.Wait()
		return err
	}
	outputReader.Close()
	feed := make(chan error, 1)
	go func() {
		defer inputWriter.Close()
		feed <- writePBM(inputWriter, path, pages, layout)
	}()
	update("", p.Title+" - sending to HP1018")
	encodeErr := encoder.Wait()
	if encodeErr != nil {
		cancel()
	}
	writeErr := writer.Wait()
	feedErr := <-feed
	if ctxErr := ctx.Err(); ctxErr != nil && (encodeErr == nil || writeErr == nil) {
		return ctxErr
	}
	if encodeErr != nil {
		return fmt.Errorf("encode ZjStream: %w", encodeErr)
	}
	if writeErr != nil {
		return fmt.Errorf("write ZjStream to /dev/lp0: %w", writeErr)
	}
	return feedErr
}
