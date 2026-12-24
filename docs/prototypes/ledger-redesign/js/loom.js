/* The clock and the threads. One engine draws the loom, the band of a job and the motion page. */
const S = { t: 0, speed: 12, held: false, heldBy: '', heldAt: 0, stream: TRANSCRIPT.slice(), lineIx: 0, nextId: 0, listeners: [] };
const less = matchMedia('(prefers-reduced-motion: reduce)');
const calm = { get matches() { return less.matches || !!UI.still; } };
/* A person merges when the project is in observe mode, or the risk is not low. */
const person = j => j.risk !== 'low' || !AM[j.repo.split('/')[1]];
const jobById = id => JOBS.concat(MORE, DONE).find(j => j.id === id);
const cur = j => { let k = -1; j.steps.forEach((s, i) => { if (s.s !== null) k = i; }); return k; };
const est = (j, from) => { let t = 0; for (let i = from; i < j.steps.length; i++) t += j.steps[i].dur; return t; };
const bump = why => S.listeners.forEach(f => f(why));
const fx = (j, type) => { j.fx = { type, at: performance.now() }; };
const fxp = (j, type, ms) => (j.fx && j.fx.type === type && !calm.matches ? Math.min(1, (performance.now() - j.fx.at) / ms) : 1);
const out3 = p => 1 - (1 - p) * (1 - p) * (1 - p);

function advance(dt) {
  S.t += dt;
  for (const j of JOBS.slice()) {
    if (j.state === 'queued' && !j.needs && !S.held) {
      if (S.t - j.queuedAt > 0.5) { j.state = 'running'; j.start = S.t; j.steps[0].s = S.t; j.runner = 'build-02'; fx(j, 'pass'); bump('start'); }
    } else if (j.state === 'running') {
      const k = cur(j), s = j.steps[k];
      j.cost += dt * 0.11;
      if (S.held && j.parked) continue;
      const left = s.s + s.dur - S.t;
      if (S.held && left > 1.2) s.dur = S.t - s.s + 1.2 * (0.6 + (parseInt(j.id, 36) % 5) / 6);
      if (left > 0) continue;
      if (j.fail === s.n) { j.state = 'failed'; j.failAt = S.t; fx(j, 'snap'); bump('fail'); continue; }
      s.e = S.t;
      if (S.held) { j.parked = true; bump('parked'); continue; }
      const nx = j.steps[k + 1];
      if (!nx) { j.state = 'ci'; j.ciEnd = S.t + 5; j.pr = j.pr || 2057 + S.nextId++; bump('ci'); continue; }
      nx.s = S.t; fx(j, 'pass');
      if (nx.kind === 'gate') { j.state = 'gate'; fx(j, 'slack'); bump('gate'); }
      else if (nx.n === 'merge' && person(j)) { j.pr = j.pr || 2057 + S.nextId++; j.state = 'held'; fx(j, 'slack'); bump('held'); }
      else bump('step');
    } else if (j.state === 'ci' && S.t > j.ciEnd && !S.held) merge(j, 'Jidoka');
  }
  if (S.t - S.lastLine > 0.9 && jobById('2f6d') && jobById('2f6d').state === 'running' && S.lineIx < NEXTLINES.length) {
    S.stream.push([S.t, NEXTLINES[S.lineIx][0], NEXTLINES[S.lineIx][1]]); S.lineIx++; S.lastLine = S.t; bump('line');
  }
  if (!S.held && !S.empty && JOBS.filter(j => ['running', 'ci'].includes(j.state)).length < 2 && S.t - (S.lastCast || 0) > 3) cast(POOL[S.nextId % POOL.length], 'api', 'default', {});
}
S.lastLine = 0;
function merge(j, who) {
  j.state = 'merged'; j.at = S.t; j.who = who; j.took = Math.max(1, Math.round(S.t - (j.start || S.t)));
  const i = JOBS.indexOf(j); if (i >= 0) JOBS.splice(i, 1);
  const m = MORE.indexOf(j); if (m >= 0) MORE.splice(m, 1);
  j.fresh = true; DONE.unshift(j); bump('merge');
}
function cast(title, repo, pipe, more) {
  const id = (0x6a00 + 37 * ++S.nextId).toString(16);
  const j = mk(id, title, repo, pipe, 'queued', null, [], Object.assign({ cost: 0, queuedAt: S.t, fresh: true, by: 'schedule', src: 'Schedule' }, more));
  S.lastCast = S.t; JOBS.push(j); bump('cast'); return j;
}
function tie(j) { /* a person approved: the slack goes, and the job runs on */
  const k = cur(j); j.steps[k].e = S.t; j.tied = S.t; fx(j, 'tie');
  if (j.steps[k + 1]) { j.steps[k + 1].s = S.t; j.state = 'running'; } else { j.state = 'ci'; j.ciEnd = S.t + 2; }
  if (!JOBS.includes(j)) { const m = MORE.indexOf(j); if (m >= 0) MORE.splice(m, 1); JOBS.push(j); }
  bump('tie');
}
function again(j, from) { /* run again from a step, on the same thread */
  j.steps.forEach((s, i) => { if (i >= from) { s.s = null; s.e = null; } });
  j.steps[from].s = S.t; j.state = 'running'; j.runs++; j.fail = null; j.failAt = null; j.over = false; j.tied = S.t; fx(j, 'tie');
  if (!JOBS.includes(j)) { const m = MORE.indexOf(j); if (m >= 0) MORE.splice(m, 1); JOBS.push(j); }
  bump('again');
}
function pull(by) {
  S.held = !S.held; S.heldAt = S.t; S.heldBy = by;
  if (!S.held) JOBS.forEach(j => { if (j.parked) { j.parked = false; const k = cur(j), nx = j.steps[k + 1]; if (nx && nx.kind === 'gate') { nx.s = S.t; j.state = 'gate'; fx(j, 'slack'); } else if (nx && nx.n === 'merge' && person(j)) { nx.s = S.t; j.state = 'held'; fx(j, 'slack'); } else if (nx) { nx.s = S.t; fx(j, 'pass'); } else { j.state = 'ci'; j.ciEnd = S.t + 3; } } });
  bump('pull');
}

/* Drawing */
const FACE = { sans: 'Archivo', mono: 'Spline Sans Mono' };
let INK = {};
function readInk() {
  const p = document.createElement('i'); document.body.append(p);
  for (const n of ['thread', 'thread-edge', 'ply', 'bed', 'bed-ink', 'bed-ink-2', 'warp', 'band', 'stop', 'wait']) { p.style.color = 'var(--color-' + n + ')'; INK[n] = getComputedStyle(p).color; }
  p.remove();
}
function fit(c) {
  const r = c.getBoundingClientRect(), d = Math.min(2, devicePixelRatio || 1);
  if (c.width !== Math.round(r.width * d) || c.height !== Math.round(r.height * d)) { c.width = Math.round(r.width * d); c.height = Math.round(r.height * d); }
  const x = c.getContext('2d'); x.setTransform(d, 0, 0, d, 0, 0); x.clearRect(0, 0, r.width, r.height); x.lineCap = 'round'; x.lineJoin = 'round';
  return [x, r];
}
function yarn(x, path, color, w, phase) {
  if (color === INK.wait || color === INK.stop) { x.strokeStyle = color === INK.wait ? INK['thread-edge'] : color; x.lineWidth = w + 2.5; x.setLineDash([]); x.stroke(path); }
  x.strokeStyle = color; x.lineWidth = w; x.setLineDash([]); x.stroke(path);
  x.strokeStyle = color === INK.wait ? INK['thread-edge'] : INK.ply; x.lineWidth = color === INK.wait ? 1 : w * 0.5; x.setLineDash([1.5, 6]); x.lineDashOffset = -(phase || 0); x.stroke(path); x.setLineDash([]);
}
const line = (x0, y0, x1, y1) => { const p = new Path2D(); p.moveTo(x0, y0); p.lineTo(x1, y1); return p; };
function peg(x, px, y, h, hollow) { x.fillStyle = hollow ? INK.band : INK['bed-ink']; x.fillRect(px - 1.5, y - h / 2, 3, h); }
function shuttle(x, sx, y, k, still) {
  const w = 20 * k, h = 6.5 * k;
  x.fillStyle = INK.thread; x.beginPath(); x.moveTo(sx - w, y); x.quadraticCurveTo(sx - w * 0.35, y - h * 1.5, sx + w, y); x.quadraticCurveTo(sx - w * 0.35, y + h * 1.5, sx - w, y); x.fill();
  x.strokeStyle = INK.bed; x.lineWidth = 2 * k; x.beginPath(); x.moveTo(sx - w * 0.5, y); x.lineTo(sx + w * 0.2, y); x.stroke();
  if (still) { x.fillStyle = INK.stop; x.fillRect(sx + w + 4, y - 9 * k, 4, 18 * k); }
}
function slack(x, x0, x1, y, depth, wait) {
  const p = new Path2D(); const w = x1 - x0;
  p.moveTo(x0, y); p.bezierCurveTo(x0 + w * 0.3, y + depth * 1.33, x0 + w * 0.7, y + depth * 1.33, x1, y);
  yarn(x, p, wait ? INK.wait : INK.thread, 4, 0);
}
function hook(x, px, y) { x.fillStyle = INK.wait; x.strokeStyle = INK['thread-edge']; x.lineWidth = 2; x.beginPath(); x.arc(px, y, 6, 0, 7); x.fill(); x.stroke(); }
function snap(x, bx, y, p) { /* p 0..1: the ends spring apart */
  const gap = 5 + 15 * out3(p), drop = 9 * out3(p); x.strokeStyle = INK.stop; x.lineWidth = 2.5;
  [[-1, -5], [-1, 1], [-1, 6]].forEach(a => { x.beginPath(); x.moveTo(bx - gap - 7, y); x.quadraticCurveTo(bx - gap, y + a[1] * 0.3, bx - gap + 7, y + a[1] * (0.6 + p)); x.stroke(); });
  const e = new Path2D(); e.moveTo(bx + gap + 6, y + drop * 0.4); e.quadraticCurveTo(bx + gap + 16, y + drop, bx + gap + 30, y + drop * 1.5); yarn(x, e, INK.stop, 3.5, 0);
  [-4, 0, 4].forEach(d => { x.beginPath(); x.moveTo(bx + gap + 7, y + drop * 0.4); x.lineTo(bx + gap - 1, y + drop * 0.2 + d); x.lineWidth = 1.75; x.strokeStyle = INK.stop; x.stroke(); });
}
function knot(x, px, y, p) { const r = 5.5 * out3(p); x.fillStyle = INK.thread; x.beginPath(); x.ellipse(px, y, r * 1.35, r, 0, 0, 7); x.fill(); x.strokeStyle = INK.bed; x.lineWidth = 1.5; x.beginPath(); x.moveTo(px - 2, y - r * 0.6); x.lineTo(px + 2, y + r * 0.6); x.stroke(); }

/* The loom: x is time, and "now" is a fixed line. */
function drawLoom(c) {
  const lanes = [...c.parentElement.querySelectorAll('.lane[data-j]')], [x, R] = fit(c);
  const slot = c.parentElement.querySelector('.slot'); if (!slot) return;
  const sr = slot.getBoundingClientRect(), L = sr.left - R.left, W = sr.width, small = W < 460;
  const past = small ? 34 : 66, ahead = small ? 13 : 21, ppm = W / (past + ahead), now = L + past * ppm, X = t => now + (t - S.t) * ppm;
  const hours = c.parentElement.querySelector('.loomhead').offsetHeight > 0, top = hours ? 36 : 0, foot = R.height - (c.parentElement.querySelector('.cast')?.offsetHeight || 0);
  const every = 10, first = Math.ceil((S.t - past + 12) / every) * every - 12;
  x.font = `400 13px "${FACE.sans}", sans-serif`; x.textAlign = 'center';
  for (let t = first; t < S.t + ahead; t += every) { const px = X(t); if (px < L || px > L + W) continue; x.fillStyle = INK.warp; x.fillRect(px - 0.5, top, 1, foot - top); if (hours && Math.abs(px - now) > 34) { x.fillStyle = INK['bed-ink-2']; x.fillText(clock(t), px, 25); } }
  x.fillStyle = S.held ? INK.stop : INK['bed-ink-2']; x.fillRect(now - (S.held ? 1.5 : 0.75), top, S.held ? 3 : 1.5, foot - top);
  if (hours) { x.fillStyle = INK['bed-ink']; x.font = `600 13px "${FACE.sans}", sans-serif`; x.fillText(S.held ? 'Stopped' : 'Now', now, 25); }
  const live = calm.matches ? 0 : performance.now() / 45;
  for (const el of lanes) {
    const j = jobById(el.dataset.j), q = el.querySelector('.slot').getBoundingClientRect(), y = q.top - R.top + q.height / 2 + 2;
    if (!j || j.state === 'merged') continue;
    x.save(); x.beginPath(); x.rect(L, y - 34, W, 68); x.clip();
    drawLane(x, j, y, { X, now, L, W, live, small });
    x.restore();
  }
}
function drawLane(x, j, y, v) {
  const X = v.X, lo = v.L + 8, k = cur(j);
  if (j.state === 'queued') {
    x.setLineDash([2, 6]); x.strokeStyle = INK['bed-ink-2']; x.lineWidth = 1.5; x.beginPath(); x.moveTo(v.now + 10, y); x.lineTo(v.L + v.W, y); x.stroke(); x.setLineDash([]);
    x.fillStyle = INK['bed-ink-2']; x.fillRect(v.now - 14, y - 11, 4, 22); x.fillRect(v.now + 4, y - 11, 4, 22); x.fillStyle = INK.thread; x.fillRect(v.now - 10, y - 7, 14, 14);
    x.strokeStyle = INK.bed; x.lineWidth = 1; for (let i = 0; i < 3; i++) { x.beginPath(); x.moveTo(v.now - 8 + i * 4, y - 7); x.lineTo(v.now - 6 + i * 4, y + 7); x.stroke(); }
    return;
  }
  const waits = ['gate', 'held', 'push'].includes(j.state), broke = j.state === 'failed';
  const stopT = waits ? j.steps[k].s : broke ? j.failAt : S.t;
  const sx = Math.max(lo, X(j.start)), ex = Math.max(lo + 30, X(stopT)), run = j.state === 'running' && !j.parked;
  if (run) { /* the usual range of this step, then the way that is left */
    const s = j.steps[k], a = X(s.s + s.use[0]), b = X(s.s + s.use[1]);
    if (b - a > 5) { x.fillStyle = INK.band; x.fillRect(a, y + 13, b - a, 5); }
    const end = X(Math.max(S.t, s.s + s.dur) + est(j, k + 1));
    x.setLineDash([1.5, 5]); x.strokeStyle = INK['bed-ink-2']; x.lineWidth = 1.5; x.beginPath(); x.moveTo(v.now + 24, y); x.lineTo(Math.max(v.now + 24, end), y); x.stroke(); x.setLineDash([]);
    let t = Math.max(S.t, s.s + s.dur); for (let i = k + 1; i < j.steps.length; i++) { if (X(t) > v.now + 26) peg(x, X(t), y, 10, true); t += j.steps[i].dur; }
  }
  if (j.state === 'ci') { x.setLineDash([1.5, 5]); x.strokeStyle = INK['bed-ink-2']; x.lineWidth = 1.5; x.beginPath(); x.moveTo(v.now + 8, y); x.lineTo(Math.max(v.now + 12, X(j.ciEnd)), y); x.stroke(); x.setLineDash([]); }
  yarn(x, line(sx, y, broke ? Math.max(sx, ex - 26) : ex, y), INK.thread, 4.5, run ? v.live : 0);
  x.font = `400 12.5px "${FACE.mono}", monospace`; x.textAlign = 'left';
  let lastR = -99;
  j.steps.forEach((s, i) => {
    if (s.s === null) return; const px = X(s.s); if (px < lo - 2) { if (i === k && !waits) label(x, s.n, lo, y, INK); return; }
    if (!(waits && i === k)) peg(x, px, y, 16); const e = i === k ? ex : X(s.e || stopT), w = x.measureText(s.n).width;
    if ((e - px > w + 10 || (i === k && !v.small)) && px > lastR + 4 && !(waits && i === k)) { x.fillStyle = INK['bed-ink-2']; const at = Math.min(px + 5, v.L + v.W - w - 4); x.fillText(s.n, at, y - 13); lastR = at + w; }
  });
  if (waits) { const p = fxp(j, 'slack', 420); slack(x, ex, Math.max(ex + 26, v.now), y, Math.min(22, (v.now - ex) * 0.18 + 6) * out3(p), true); hook(x, ex, y); peg(x, v.now, y, 12); }
  if (broke) snap(x, ex, y, fxp(j, 'snap', 320));
  if (j.tied !== undefined && X(j.tied) > lo) { knot(x, X(j.tied), y, fxp(j, 'tie', 260)); }
  if (j.state === 'running') { const p = fxp(j, 'pass', 240), dash = Math.sin(p * Math.PI) * 14; shuttle(x, v.now + (j.parked ? -4 : dash), y, v.small ? 0.8 : 1, j.parked); }
  if (j.state === 'ci') { x.fillStyle = INK.thread; x.beginPath(); x.arc(v.now, y, 5, 0, 7); x.fill(); }
}
function label(x, s, px, y) { x.fillStyle = INK['bed-ink-2']; x.fillText(s, px, y - 13); }

/* The band of one job: x is the step, so that a short step is as easy to pick as a long one. */
function drawBand(c, j) {
  const [x, R] = fit(c), st = [...c.parentElement.querySelectorAll('.station')]; if (!st.length) return;
  /* The steps are side by side, or one under the other on a narrow page. Then the thread goes down. */
  const box = st.map(e => e.getBoundingClientRect()), down = box.length > 1 && box[1].top > box[0].top + 8, b = box.map(r => (down ? [r.top - R.top - 4, r.bottom - R.top - 4] : [r.left - R.left, r.right - R.left])), y = down ? 16 : 64;
  if (down) x.transform(0, 1, 1, 0, 0, 0);
  const live = calm.matches ? 0 : performance.now() / 45, k = j.state === 'merged' ? j.steps.length - 1 : cur(j), waits = ['gate', 'held', 'push'].includes(j.state), broke = j.state === 'failed' || j.state === 'cut';
  if (k < 0) { x.setLineDash([2, 6]); x.strokeStyle = INK['bed-ink-2']; x.lineWidth = 1.5; x.beginPath(); x.moveTo(b[0][0] + 12, y); x.lineTo(b[b.length - 1][1], y); x.stroke(); x.setLineDash([]); st.forEach((e, i) => peg(x, b[i][0] + 12, y, 12, true)); return; }
  const w = b[k][1] - b[k][0], s = j.steps[k]; let ex = b[k][1];
  if (j.state === 'running') { const f = s.e ? 1 : Math.min(0.94, (S.t - s.s) / (s.dur * 1.02)); ex = b[k][0] + 12 + (w - 28) * f; }
  if (waits) ex = b[k][0] + 16; if (broke) ex = b[k][0] + w * 0.5; if (j.state === 'ci') ex = b[k][1] - 20;
  if (k < b.length - 1 || j.state === 'running') { x.setLineDash([1.5, 6]); x.strokeStyle = INK['bed-ink-2']; x.lineWidth = 1.5; x.beginPath(); x.moveTo(waits ? b[k][1] : ex + (broke ? 60 : 12), y); x.lineTo(b[b.length - 1][1], y); x.stroke(); x.setLineDash([]); }
  yarn(x, line(b[0][0] + 12, y, broke ? ex - 28 : ex, y), INK.thread, 6, j.state === 'running' ? live : 0);
  st.forEach((e, i) => { if (!(waits && i === k)) peg(x, b[i][0] + 12, y, i <= k ? 24 : 12, i > k); });
  if (waits) { const p = fxp(j, 'slack', 420); slack(x, ex, b[k][1] - 4, y, 24 * out3(p), true); hook(x, ex, y); }
  if (broke) snap(x, ex, y, fxp(j, 'snap', 320));
  if (j.tied !== undefined && k > 0) knot(x, b[k][0] + 12, y, fxp(j, 'tie', 260));
  if (j.state === 'running') shuttle(x, ex, y, 1.25, j.parked);
}

/* The time of day, and lengths of time */
function clock(t) { const m = ((14 * 60 + 12 + Math.floor(t + 1e-6)) % 1440 + 1440) % 1440; return String(Math.floor(m / 60)).padStart(2, '0') + ':' + String(m % 60).padStart(2, '0'); }
function span(m) { m = Math.max(0, m); if (m < 1) return Math.max(1, Math.round(m * 60)) + 's'; if (m < 60) return Math.floor(m) + 'm'; if (m < 1440) return Math.floor(m / 60) + 'h ' + Math.floor(m % 60) + 'm'; return Math.floor(m / 1440) + 'd'; }
function spanS(m) { const s = Math.max(0, Math.round(m * 60)); return s < 60 ? s + 's' : Math.floor(s / 60) + 'm ' + String(s % 60).padStart(2, '0') + 's'; }
