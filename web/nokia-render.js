import {getDocument, GlobalWorkerOptions} from '/pdfjs/pdf.mjs';

const assets = '/pdfjs/';
GlobalWorkerOptions.workerSrc = assets + 'pdf.worker.mjs';

const bayer = [0, 8, 2, 10, 12, 4, 14, 6, 3, 11, 1, 9, 15, 7, 13, 5];

const verticalMargin = 96;
const fastDPI = 120;
const balancedDPI = 300;
const canvasPixels = 8500000;

function placement(page, layout, options) {
  const {Width: width, Height: height, XDPI: xdpi, ClipX: clipX} = layout;
  const sx = xdpi / 72;
  const sy = 600 / 72;
  const view = page.getViewport({scale: 1});
  const landscape = options.orientation === 'landscape' ||
    (options.orientation === 'auto' && view.width > view.height);
  const availableX = (width - 2 * clipX) / sx;
  const availableY = (height - 2 * verticalMargin) / sy;
  const logicalWidth = landscape ? availableY : availableX;
  const logicalHeight = landscape ? availableX : availableY;
  const fit = options.fit ? Math.min(logicalWidth / view.width, logicalHeight / view.height) : 1;
  const viewport = page.getViewport({scale: fit});
  const x = Math.max(0, (logicalWidth - viewport.width) / 2);
  const y = Math.max(0, (logicalHeight - viewport.height) / 2);
  const transform = landscape
    ? [0, sy, -sx, 0, width - clipX - sx*y, verticalMargin + sy*x]
    : [sx, 0, 0, sy, clipX + sx*x, verticalMargin + sy*y];
  return {viewport, transform};
}

async function renderCanvas(page, context, viewport, transform, signal) {
  signal.throwIfAborted();
  const render = page.render({canvasContext:context, viewport, transform, background:'white', intent:'print'});
  const abort = () => render.cancel();
  signal.addEventListener('abort', abort, {once:true});
  try { await render.promise; } finally { signal.removeEventListener('abort', abort); }
}

function grayscale(data, pixel) {
  return (77*data[pixel] + 150*data[pixel+1] + 29*data[pixel+2]) >> 8;
}

async function rasterizeFull(page, layout, options, signal) {
  const {Width: width, Height: height, ClipX: clipX} = layout;
  const {viewport, transform} = placement(page, layout, options);
  const stride = Math.ceil(width / 8);
  const bitmap = new Uint8Array(stride * height);
  const canvas = document.createElement('canvas');
  const bandRows = Math.max(1, Math.floor(8000000 / width));
  canvas.width = width;
  try {
    for (let top = 0; top < height; top += bandRows) {
      signal.throwIfAborted();
      const rows = Math.min(bandRows, height - top);
      canvas.height = rows;
      const context = canvas.getContext('2d', {alpha: false, willReadFrequently: true});
      const shifted = [...transform];
      shifted[5] -= top;
      await renderCanvas(page, context, viewport, shifted, signal);
      const data = context.getImageData(0, 0, width, rows).data;
      for (let row = 0; row < rows; row++) {
        const y = top + row;
        if (y < verticalMargin || y >= height - verticalMargin) continue;
        for (let col = clipX; col < width - clipX; col++) {
          const p = (row * width + col) * 4;
          const gray = grayscale(data, p);
          if (gray < bayer[(y & 3)*4 + (col & 3)]*16 + 8) {
            bitmap[y*stride + (col>>3)] |= 128 >> (col & 7);
          }
        }
      }
    }
    return bitmap;
  } finally {
    canvas.width = canvas.height = 0;
    page.cleanup();
  }
}

async function packScaled(context, layout, sourceWidth, sourceHeight, signal) {
  const {Width: width, Height: height, ClipX: clipX} = layout;
  const stride = Math.ceil(width / 8);
  const bitmap = new Uint8Array(stride * height);
  const grayscaleRow = new Uint8Array(sourceWidth);
  const sourceColumns = Uint16Array.from({length: width}, (_, x) => Math.floor(x * sourceWidth / width));
  const threshold = Uint8Array.from(bayer, value => value * 16 + 8);
  const rowsPerRead = 128;
  for (let top = 0; top < sourceHeight; top += rowsPerRead) {
    signal.throwIfAborted();
    const count = Math.min(rowsPerRead, sourceHeight - top);
    const data = context.getImageData(0, top, sourceWidth, count).data;
    for (let row = 0; row < count; row++) {
      const y0 = Math.max(verticalMargin, Math.ceil((top + row) * height / sourceHeight));
      const y1 = Math.min(height - verticalMargin, Math.ceil((top + row + 1) * height / sourceHeight));
      if (y0 >= y1) continue;
      let firstInk = sourceWidth;
      let lastInk = -1;
      for (let x = 0; x < sourceWidth; x++) {
        const gray = grayscale(data, (row * sourceWidth + x) * 4);
        grayscaleRow[x] = gray;
        if (gray < 248) {
          if (firstInk === sourceWidth) firstInk = x;
          lastInk = x;
        }
      }
      if (lastInk < 0) continue;
      const x0 = Math.max(clipX, Math.ceil(firstInk * width / sourceWidth));
      const x1 = Math.min(width - clipX, Math.ceil((lastInk + 1) * width / sourceWidth));
      for (let y = y0; y < y1; y++) {
        const rowOffset = y * stride;
        const ditherRow = (y & 3) * 4;
        for (let x = x0; x < x1; x++) {
          if (grayscaleRow[sourceColumns[x]] < threshold[ditherRow + (x & 3)]) {
            bitmap[rowOffset + (x >> 3)] |= 128 >> (x & 7);
          }
        }
      }
    }
    // Yield between bands so a large photo does not block cancellation.
    await new Promise(resolve => setTimeout(resolve, 0));
  }
  return bitmap;
}

async function rasterizeFast(page, layout, options, signal) {
  const {Width: width, Height: height, XDPI: xdpi} = layout;
  const {viewport, transform} = placement(page, layout, options);
  const detailDPI = options.renderDetail === 'fast' ? balancedDPI : fastDPI;
  const dpi = Math.min(detailDPI, Math.sqrt(canvasPixels * xdpi * 600 / (width * height)));
  const sourceWidth = Math.floor(width * dpi / xdpi);
  const sourceHeight = Math.floor(height * dpi / 600);
  const scaleX = sourceWidth / width;
  const scaleY = sourceHeight / height;
  const scaled = transform.map((value, index) => value * (index % 2 === 0 ? scaleX : scaleY));
  const canvas = document.createElement('canvas');
  canvas.width = sourceWidth;
  canvas.height = sourceHeight;
  try {
    const context = canvas.getContext('2d', {alpha: false, willReadFrequently: true});
    await renderCanvas(page, context, viewport, scaled, signal);
    return await packScaled(context, layout, sourceWidth, sourceHeight, signal);
  } finally {
    canvas.width = canvas.height = 0;
    page.cleanup();
  }
}

export async function prepareRaster(file, options, signal, progress) {
  if (file.size > 20 * 1024 * 1024) throw new Error('PDF exceeds 20 MiB');
  const task = getDocument({
    data: new Uint8Array(await file.arrayBuffer()),
    cMapUrl: assets + 'cmaps/',
    cMapPacked: true,
    standardFontDataUrl: assets + 'standard_fonts/',
    wasmUrl: assets + 'wasm/',
    iccUrl: assets + 'iccs/',
    isEvalSupported: false,
    enableXfa: false,
    maxImageSize: 24000000
  });
  const abort = () => task.destroy().catch(() => {});
  signal.addEventListener('abort', abort, {once:true});
  try {
    signal.throwIfAborted();
    const pdf = await task.promise;
    const metadata = JSON.stringify({name:file.name, totalPages:pdf.numPages, options});
    const response = await fetch('/api/raster-plan', {
      method:'POST', headers:{'Content-Type':'application/json'}, body:metadata, signal
    });
    const plan = await response.json();
    if (!response.ok) throw new Error(plan.error || 'Cannot prepare raster job');
    const body = new FormData();
    body.append('metadata', metadata);
    let compressed = 0;
    for (const number of plan.Pages) {
      signal.throwIfAborted();
      progress('Rendering page ' + number + '…');
      const page = await pdf.getPage(number);
      const rasterize = options.renderDetail === 'full' ? rasterizeFull : rasterizeFast;
      const bitmap = await rasterize(page, plan.Layout, options, signal);
      const stream = new Blob([bitmap]).stream().pipeThrough(new CompressionStream('gzip'));
      const raster = await new Response(stream).blob();
      compressed += raster.size;
      if (compressed > plan.MaxBytes - 128*1024) throw new Error('Raster exceeds 24 MiB. Print fewer pages at a time.');
      body.append(String(number), raster, number + '.gz');
    }
    return body;
  } finally {
    signal.removeEventListener('abort', abort);
    await task.destroy().catch(() => {});
  }
}
