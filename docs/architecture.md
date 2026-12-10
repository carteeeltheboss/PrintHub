# How PrintHub works

## Two backends

The same browser interface serves both installations. The CUPS backend receives the original PDF, uses pdfinfo to validate the page count, and sends selected passes to the configured CUPS queue with lp. CUPS handles conversion and spooling. PrintHub follows CUPS job state and removes its uploaded copy afterward.

On the Nokia, the PDF stays in the browser. The browser loads PDF.js from the Nokia, asks the server to validate the selected page range and paper layout, then renders each selected page into a grayscale canvas and packs it into a one-bit monochrome raster with ordered dithering. It gzip-compresses those page bitmaps for upload.

The Nokia validates the expected raster size for every page and holds the compressed pages in a temporary spool directory. On each pass it decompresses the selected pages, feeds them to the static foo2zjs encoder as PBM, and streams the resulting ZjStream to /dev/lp0. Each selected page is rendered once per submission. Copies and duplex passes reuse the uploaded bitmaps.

Native jobs follow a second path into the Nokia backend. The client renders pages as Apple Raster or PWG Raster and sends them to the IPP endpoint. PrintHub converts those rasters into the same monochrome spool used by the browser route. Both routes share the queue, firmware readiness check, USB output, and persistent job history.

## Settings and rendering

| Nokia mode | Browser rendering | Typical use |
| --- | --- | --- |
| Fast | One canvas render per page at 120 dpi | Everyday pages and phones |
| Balanced | One canvas render per page at up to 300 dpi | Smaller text and finer detail |
| Full detail | Native print resolution, rendered in bounded strips | Fine graphics when fidelity matters most |

Fast and Balanced scale the bitmap to the selected printer resolution. The resolution setting still controls the size of the printer stream. The detail mode determines how much information the browser captures from the original PDF. Full detail may redraw a complex page for every strip.

Paper size controls the page dimensions. The form offers A4, A5, Letter, and Legal. Fit scales the PDF into the printable area, and the HP1018 layout uses about 4 mm of margin per edge. PrintHub can rotate landscape pages for the printer's feed direction. Draft mode uses the encoder's toner-saving flag on the Nokia.

Manual duplex sends the fronts, pauses for a paper reload, and sends the backs in the selected order. Each copy has its own reload step. The prompt identifies the unpaired sheet for odd page counts. Cancellation stops future work, and pages already sent to the printer can still appear.

## Firmware and job history

The HP1018 can reappear on USB immediately after power-on while its print firmware is still absent. PrintHub reads the printer's IEEE 1284 device ID first. If the ID lacks a firmware version, it writes the existing sihp1018.dl to /dev/lp0. It then waits five seconds and confirms readiness before printing. This order avoids the USB status error seen when querying a cold printer too early.

The Nokia accepts one job at a time. The browser limits PDF input to 20 MiB and the server caps compressed raster uploads at 24 MiB. Both backends accept up to 200 source pages and 500 requested impressions. Temporary job files are deleted on completion or cancellation. The Nokia also clears leftover spool directories when the service starts.

History retains up to 50 finished, failed, or cancelled jobs and their print settings. History contains filenames and metadata. Uploaded PDF and raster data are temporary.

## Validation

Run the automated tests on the build host. With Poppler installed, this includes the HTTP PDF and duplex flow. The suite also covers page selection, CUPS and IPP handling, cancellation, history persistence, Nokia raster dimensions, and PBM generation.

~~~sh
go test -race ./...
~~~

The tested Nokia printed through /dev/lp0 with WSL CUPS stopped. Browser-driven checks sent two copies of a two-page PDF and completed both manual duplex passes. Service restarts and rollback preserved history. A cold-start test confirmed that the printer initially had no firmware version and reported 20051028 after PrintHub loaded it. The owner confirmed physical printing after a printer power cycle.

| Check | Observed result |
| --- | --- |
| Nokia memory and storage | About 6–8 MiB server RSS, with about 15 MiB per release including browser assets |
| Browser-to-USB timing | Two copies of a two-page job reached the printer interface in about 3.4 seconds |
| Cold printer recovery | One test PDF reached the printer in about 11.5 seconds, including firmware initialization |
| Three-page rendering with 4× Chromium CPU throttling | Original full detail took 6.0 seconds. Balanced took about 2.6 seconds. Fast at 120 dpi took about 2.0 seconds in the follow-up run |
| Bitmap compatibility | Full detail matched the original renderer on the fixture. Balanced matched the earlier 300 dpi renderer |

These are measurements from one Nokia and controlled browser tests. Rendering time varies with the document and browser. Browser-to-USB timing measures handoff to the printer interface. Router boot autostart remains unverified.

### Time rendering without submitting a print job

On the Nokia page, choose a representative PDF in the file picker. With the page's developer console open, this snippet runs the same browser preparation step for each mode. It requests the raster layout and builds the compressed request in memory. It leaves the print queue alone.

~~~js
const file = document.querySelector('[name=pdf]').files[0];
const { prepareRaster } = await import('/nokia-render.js');

for (const renderDetail of ['quick', 'fast', 'full']) {
  const options = {
    printer: 'HP1018', copies: 1, range: '', paper: 'Letter',
    orientation: 'auto', sides: 'single', backOrder: 'normal',
    quality: 'default', resolution: '1200x600dpi', fit: true, renderDetail
  };
  const started = performance.now();
  await prepareRaster(file, options, new AbortController().signal, () => {});
  console.log(renderDetail, Math.round(performance.now() - started), 'ms');
}
~~~

In this API, quick is the 120 dpi Fast mode and fast is the original 300 dpi mode now labeled Balanced. Repeat with the same PDF, paper size, and resolution for comparable results.

## Source map

| File | Responsibility |
| --- | --- |
| [main.go](../main.go) | HTTP routes, settings validation, queue, job lifecycle, and manual duplex |
| [cups.go](../cups.go) | CUPS integration, PDF validation, and IPP status |
| [nokia.go](../nokia.go) | USB identity, firmware and readiness checks, PBM streaming, and the encoder process |
| [raster.go](../raster.go) | Nokia raster planning, browser upload validation, and temporary spool |
| [native_ipp.go](../native_ipp.go), [native_mdns.go](../native_mdns.go), and [native_raster.go](../native_raster.go) | Native queue, Wi-Fi discovery, and Apple Raster and PWG Raster conversion |
| [history.go](../history.go) | Bounded job history and atomic file updates |
| [web/app.js](../web/app.js) and [web/nokia-render.js](../web/nokia-render.js) | Browser interface and PDF.js rasterization |
| [scripts/](../scripts/) | WSL firmware helper and Nokia build, deploy, service control, and rollback |
