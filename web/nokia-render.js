import {getDocument, GlobalWorkerOptions} from '/pdfjs/pdf.mjs';

const assets = '/pdfjs/';
GlobalWorkerOptions.workerSrc = assets + 'pdf.worker.mjs';

const bayer = [0, 8, 2, 10, 12, 4, 14, 6, 3, 11, 1, 9, 15, 7, 13, 5];

async function rasterize(page, layout, options, signal) {
  const {Width: width, Height: height, XDPI: xdpi, ClipX: clipX} = layout;
  const sx = xdpi / 72;
  const sy = 600 / 72;
  const view = page.getViewport({scale: 1});
  const landscape = options.orientation === 'landscape' ||
    (options.orientation === 'auto' && view.width > view.height);
  const availableX = (width - 2 * clipX) / sx;
  const availableY = (height - 192) / sy;
  const logicalWidth = landscape ? availableY : availableX;
  const logicalHeight = landscape ? availableX : availableY;
  const fit = options.fit ? Math.min(logicalWidth / view.width, logicalHeight / view.height) : 1;
  const viewport = page.getViewport({scale: fit});
  const x = Math.max(0, (logicalWidth - viewport.width) / 2);
  const y = Math.max(0, (logicalHeight - viewport.height) / 2);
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
      const transform = landscape
        ? [0, sy, -sx, 0, width - clipX - sx*y, 96 + sy*x - top]
        : [sx, 0, 0, sy, clipX + sx*x, 96 + sy*y - top];
      const render = page.render({canvasContext:context, viewport, transform, background:'white', intent:'print'});
      const abort = () => render.cancel();
      signal.addEventListener('abort', abort, {once:true});
      try { await render.promise; } finally { signal.removeEventListener('abort', abort); }
      const data = context.getImageData(0, 0, width, rows).data;
      for (let row = 0; row < rows; row++) {
        const y = top + row;
        if (y < 96 || y >= height - 96) continue;
        for (let col = clipX; col < width - clipX; col++) {
          const p = (row * width + col) * 4;
          const gray = (77*data[p] + 150*data[p+1] + 29*data[p+2]) >> 8;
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
