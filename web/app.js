'use strict';

const printerStatus = document.getElementById('printer');
const jobs = document.getElementById('jobs');
const form = document.getElementById('print');
const submit = document.getElementById('submit');
const result = document.getElementById('result');
const settings = form.elements;
const stopUpload = document.getElementById('stop-upload');
const renderDetail = document.getElementById('render-detail');
let uploadController;
let rasterMode = false;
const historyPanel = document.getElementById('history');
const historyStatus = document.getElementById('history-status');
const historyJobs = document.getElementById('history-jobs');
const ended = new Set(['finished', 'failed', 'cancelled']);
let historyLatest;
let loadingHistory = false;
const resuming = new Set();
let previousRows;
let printer;
let checking = false;
let sending = false;
let printerBusy = false;

async function request(path, options) {
  const response = await fetch(path, options);
  const data = await response.json();
  if (!response.ok) throw new Error(data.error || 'Request failed');
  return data;
}

function updateButton() {
  submit.disabled = sending || printerBusy || !printer || printer.connection === 'disconnected' || printer.state === 'disabled';
}

function showJobs(entries) {
  const snapshot = JSON.stringify(entries);
  if (snapshot === previousRows) return;
  previousRows = snapshot;
  const rows = entries.map(({text, resume, cancel}) => {
    const row = document.createElement('li');
    row.textContent = text;
    if (resume) {
      const button = document.createElement('button');
      button.type = 'button';
      button.textContent = 'Paper loaded · Continue';
      button.disabled = resuming.has(resume);
      button.addEventListener('click', async () => {
        if (resuming.has(resume)) return;
        resuming.add(resume);
        button.disabled = true;
        try {
          await request('/api/jobs/' + encodeURIComponent(resume) + '/continue', {method: 'POST'});
        } catch (error) {
          result.textContent = error.message;
          button.disabled = false;
          return;
        } finally {
          resuming.delete(resume);
        }
        await refresh();
      });
      row.append(' ', button);
    }
    if (cancel && !resuming.has(cancel)) {
      const button = document.createElement('button');
      button.type = 'button';
      button.textContent = 'Cancel';
      button.addEventListener('click', async () => {
        if (!window.confirm('Cancel this job? Sheets already sent may still print.')) return;
        button.disabled = true;
        try {
          await request('/api/jobs/' + encodeURIComponent(cancel) + '/cancel', {method:'POST'});
          await refresh();
        } catch (error) {
          result.textContent = error.message;
          button.disabled = false;
        }
      });
      row.append(' ', button);
    }
    return row;
  });
  jobs.replaceChildren(...rows);
}

function jobEntry(job) {
  const id = job.cupsJob ? ' (' + job.cupsJob + ')' : '';
  const summary = job.name + ' — ' + job.status + id;
  if (job.status === 'failed') return {text: summary + ' — ' + job.message};
  if (job.status !== 'awaiting-paper') {
    return {text: summary, cancel: !ended.has(job.status) && job.status !== 'cancelling' ? job.id : undefined};
  }
  const back = job.options.backOrder === 'reverse' ? [...job.back].reverse() : job.back;
  const edge = job.options.sides === 'long' ? 'long' : 'short';
  const odd = job.unpaired ? ' Set aside the sheet with page ' + job.unpaired + '.' : '';
  return {
    text: job.name + ' — Copy ' + job.copy + '/' + job.options.copies +
      '. Front pages: ' + job.front.join(', ') + '.' + odd +
      ' Reload for ' + edge + '-edge binding. Back pages: ' + back.join(', ') + '.',
    resume: job.id, cancel: job.id
  };
}

function historyEntry(job) {
  const row = document.createElement('li');
  const details = document.createElement('details');
  const summary = document.createElement('summary');
  summary.textContent = [job.name, job.status, new Date(job.updated).toLocaleString()].join(' · ');
  const options = job.options;
  const fields = {
    Printer: options.printer,
    Copies: options.copies,
    Sides: {single: 'Single-sided', long: 'Recto verso (long edge)', short: 'Recto verso (short edge)'}[options.sides],
    'Page range': options.range || 'All',
    'Pages selected': job.selected.length === job.totalPages ? 'All ' + job.totalPages : job.selected.join(', ') + ' of ' + job.totalPages,
    Paper: options.paper,
    Orientation: options.orientation,
    Quality: options.quality,
    Resolution: options.resolution,
    'Fit to paper': options.fit ? 'Yes' : 'No'
  };
  if (options.renderDetail) fields.Rendering = {
    quick: 'Fast (120 dpi)', fast: '300 dpi detail', full: 'Full detail'
  }[options.renderDetail];
  if (options.sides !== 'single') fields['Back-side order'] = options.backOrder;
  if (job.cupsJob) fields['CUPS job'] = job.cupsJob;
  if (job.status !== 'finished') fields.Result = job.message;
  const list = document.createElement('dl');
  for (const [label, value] of Object.entries(fields)) {
    const name = document.createElement('dt');
    const text = document.createElement('dd');
    name.textContent = label;
    text.textContent = value;
    list.append(name, text);
  }
  details.append(summary, list);
  row.append(details);
  return row;
}

async function loadHistory() {
  if (!historyPanel.open || loadingHistory) return;
  loadingHistory = true;
  try {
    const entries = await request('/api/history');
    const latest = entries[0]?.id ?? null;
    if (latest !== historyLatest) historyJobs.replaceChildren(...entries.map(historyEntry));
    historyLatest = latest;
    historyStatus.textContent = entries.length ? '' : 'No past jobs';
  } catch (error) {
    historyStatus.textContent = 'History unavailable: ' + error.message;
  } finally {
    loadingHistory = false;
  }
}

async function refresh() {
  if (checking) return;
  checking = true;
  try {
    const status = await request('/api/status');
    rasterMode = Boolean(status.raster);
    renderDetail.hidden = !rasterMode;
    printerBusy = rasterMode && status.jobs.some(job => !ended.has(job.status));
    printer = status.printers.find(item => item.hp1018) || status.printers[0];
    printerStatus.textContent = printer
      ? [printer.description, printer.connection || 'connection unknown', printer.state].join(' · ')
      : 'No printer configured';
    settings.quality.disabled = settings.resolution.disabled = !printer?.hp1018;
    const entries = status.jobs.map(jobEntry);
    const shown = new Set(status.jobs.map(job => job.cupsJob));
    for (const id of status.cupsJobs) {
      if (!shown.has(id)) entries.push({text: id + ' — in CUPS queue'});
    }
    showJobs(entries.length ? entries : [{text: 'No jobs'}]);
    const latest = status.jobs.find(job => ended.has(job.status))?.id ?? null;
    if (latest !== historyLatest) loadHistory();
  } catch (error) {
    printer = undefined;
    printerStatus.textContent = 'Printer check failed: ' + error.message;
    showJobs([{text: 'Queue unavailable'}]);
  } finally {
    checking = false;
    updateButton();
  }
}

form.addEventListener('submit', async event => {
  event.preventDefault();
  if (submit.disabled) return;
  sending = true;
  updateButton();
  result.textContent = 'Uploading…';
  const fields = new FormData(form);
  const options = {
    printer: printer.id,
    copies: Number(fields.get('copies')),
    range: fields.get('range'),
    paper: fields.get('paper'),
    orientation: fields.get('orientation'),
    sides: fields.get('sides'),
    backOrder: fields.get('backOrder'),
    quality: fields.get('quality') || 'default',
    resolution: fields.get('resolution') || 'default',
    fit: fields.has('fit')
  };
  const controller = new AbortController();
  uploadController = controller;
  stopUpload.hidden = false;
  const timer = setTimeout(() => controller.abort(), 5*60*1000);
  try {
    let body;
    if (rasterMode) {
      options.renderDetail = fields.get('renderDetail');
      const renderer = await import('/nokia-render.js');
      body = await renderer.prepareRaster(fields.get('pdf'), options, controller.signal, text => { result.textContent = text; });
    } else {
      body = new FormData();
      body.append('pdf', fields.get('pdf'));
      body.append('options', JSON.stringify(options));
    }
    result.textContent = 'Uploading…';
    await request(rasterMode ? '/api/raster-jobs' : '/api/jobs', {method:'POST', body, signal:controller.signal});
    settings.pdf.value = '';
    result.textContent = 'Job accepted.';
    await refresh();
  } catch (error) {
    result.textContent = controller.signal.aborted ? 'Upload cancelled or timed out.' : error.message;
  } finally {
    clearTimeout(timer);
    uploadController = undefined;
    stopUpload.hidden = true;
    sending = false;
    updateButton();
  }
});

settings.sides.addEventListener('change', () => {
  document.getElementById('back-order').hidden = settings.sides.value === 'single';
});
stopUpload.addEventListener('click', () => uploadController?.abort());
historyPanel.addEventListener('toggle', loadHistory);
document.getElementById('refresh').addEventListener('click', refresh);
document.addEventListener('visibilitychange', () => { if (!document.hidden) refresh(); });
setInterval(() => { if (!document.hidden) refresh(); }, 5000);
refresh();
