/* Routes, the rail and the cord, dialogs, and the review bar */
{
const $ = (s, r) => (r || document).querySelector(s), $$ = (s, r) => [...(r || document).querySelectorAll(s)];
const frm = $('#frame'), side = $('#side'), app = $('#app'), scroll = $('#scroll'), rail = $('#rail'), over = $('#over'), msg = $('#msg');
const NAV = [['floor', 'Floor'], ['jobs', 'Jobs'], ['pipelines', 'Factory'], ['runners', 'Runners'], ['insights', 'Insights']];
const SUB = { pipelines: [['pipelines', 'Pipelines'], ['agents', 'Agents'], ['automations', 'Automations'], ['evals', 'Evals']], settings: [['set-projects', 'Projects'], ['set-integrations', 'Integrations'], ['set-team', 'Team'], ['set-tokens', 'Tokens'], ['set-account', 'Account']] };
const R = { nav: 'side', sideOpen: true, sideFloat: false, view: 'full', role: 'Admin', phone: false, paused: false, pop: false, panel: '', last: '', lastRoute: '', hold: null, drag: null, dirty: false };

/* A sample job keeps its first state, so that a link to a state always shows that state. */
const FIRST = Object.fromEntries(JOBS.concat(MORE).map(j => [j.id, JSON.stringify(j)]));
const ALSO = new Set(MORE.map(j => j.id));
function restore(id) {
  if (!FIRST[id]) return;
  const now = jobById(id), j = JSON.parse(FIRST[id]);
  if (now && now.state === j.state && now.runs === j.runs) return;
  [JOBS, MORE, DONE].forEach(l => { const i = l.findIndex(x => x.id === id); if (i >= 0) l.splice(i, 1); });
  const sh = v => (v === null || v === undefined ? v : v + S.t);
  j.start = sh(j.start); j.failAt = sh(j.failAt); j.queuedAt = sh(j.queuedAt); j.ciEnd = sh(j.ciEnd); j.steps.forEach(s => { s.s = sh(s.s); s.e = sh(s.e); });
  (ALSO.has(id) ? MORE : JOBS).push(j); delete UI.step[id]; delete UI.seen[id];
  if (id === '2f6d') { S.stream = TRANSCRIPT.map(l => [l[0] + S.t, l[1], l[2]]); S.lineIx = 0; S.lastLine = S.t; }
}

/* Every view, in the order of the review bar */
const VIEWLIST = [
  ['Work', [['floor', 'Floor'], ['jobs', 'Jobs'], ['new', 'New job']]],
  ['One job', [['job-4e1c', 'Waits at a gate'], ['job-91bd', 'Waits for a merge'], ['job-d510', 'Push held'], ['job-8aa0', 'Asks to start other jobs'], ['job-2f6d', 'Running'], ['job-b38e', 'Waits for checks'], ['job-70aa', 'Queued'], ['job-c07a', 'Stopped at a check'], ['job-5c19', 'Over budget'], ['job-f201', 'Fork beside its first job'], ['job-e774', 'Merged'], ['job-3b02', 'Cancelled']]],
  ['Factory', [['pipelines', 'Pipelines'], ['pipeline-schema-change', 'One pipeline'], ['agents', 'Agents'], ['automations', 'Automations'], ['evals', 'Evals']]],
  ['Machines and figures', [['runners', 'Runners'], ['insights', 'Insights']]],
  ['Settings', [['set-projects', 'Projects'], ['set-integrations', 'Integrations'], ['set-github', 'GitHub'], ['set-linear', 'Linear'], ['set-team', 'Team'], ['set-tokens', 'Tokens'], ['set-account', 'My account']]],
  ['Public site', [['site', 'Landing page']]],
  ['Way in', [['signin', 'Sign in']]],
  ['About the design', [['motion', 'Every motion'], ['parts', 'Colour, type and parts'], ['reasons', 'Why it looks like this']]],
];
const FLAT = VIEWLIST.flatMap(g => g[1]);
const here = () => location.hash.slice(1) || 'floor';

function route() {
  const h = here(); let m;
  if ((m = h.match(/^job-([a-z0-9]+)$/))) {
    const j = jobById(m[1]);
    return { nav: 'jobs', html: () => renderJob(m[1]), note: !j ? 'jobs' : j.over && j.state === 'failed' ? 'budget' : j.linked && j.state === 'gate' ? 'linked' : j.fork && j.state === 'held' ? 'fork' : j.state, title: j ? j.title : 'No such job' };
  }
  if ((m = h.match(/^pipeline-([a-z-]+)$/))) return { nav: 'pipelines', html: () => pipeline(m[1]), note: 'pipeline', title: 'Pipeline ' + m[1] };
  if ((m = h.match(/^eval-([a-z0-9]+)$/))) return { nav: 'pipelines', html: () => evals(m[1]), note: 'evals', title: 'Evals' };
  if (h === 'jobs-merged') { UI.jv = 'merged'; history.replaceState(null, '', '#jobs'); return route(); }
  const v = VIEWS[h] ? h : 'floor', d = VIEWS[v];
  return { nav: d.nav, bare: d.bare, site: d.site, html: () => d.render(), empty: d.empty, after: d.after, note: v.startsWith('set-') ? 'settings' : v, title: d.title };
}
const bone = (w, h) => `<div class="sk" style="width:${w};height:${h}px"></div>`;
function loading(r) {
  const lead = `<div class="wrap ${r.note === 'floor' ? 'floorhead' : ''}" role="status"><span class="sr">Loading</span><div class="stack" style="gap:var(--space-3)">${bone('min(420px,70%)', 32)}${bone('min(300px,50%)', 16)}</div>`;
  if (r.note === 'floor' || here().startsWith('job-')) return `${lead}</div><section class="bed"><div class="wrap" style="padding-block:var(--space-8);gap:var(--space-10)">${Array.from({ length: r.note === 'floor' ? 6 : 2 }, (_, i) => `<div class="row" style="flex-wrap:nowrap;height:32px">${bone('min(240px,40%)', 16)}<span style="flex:1"></span>${bone('88px', 16)}</div>`).join('')}</div></section><div class="wrap"><div class="cols">${bone('100%', 280)}${bone('100%', 200)}</div></div>`;
  return `${lead}<div class="sheet pad stack">${Array.from({ length: 6 }, (_, i) => `<div class="row" style="flex-wrap:nowrap">${bone(`${46 - i * 4}%`, 16)}<span style="flex:1"></span>${bone('12%', 16)}</div>`).join('')}</div></div>`;
}

/* Render. Text in fields, open files, focus and scroll stay when the same view draws again. */
function render(force) {
  if (R.hold || R.drag || (document.activeElement && document.activeElement.tagName === 'SELECT' && !force)) { R.dirty = true; return; }
  R.dirty = false;
  const r = route(), same = R.lastRoute === here();
  drawRail(r); frm.classList.toggle('viewer', R.role === 'Viewer'); frm.classList.toggle('still', !!UI.still);
  const html = r.site ? r.html() : R.view === 'loading' ? loading(r) : R.view === 'empty' && r.empty ? r.empty() : r.html();
  if (html === R.last && same) return;
  const keep = same ? { v: $$('input[id],textarea[id],select[id]', scroll).map(e => [e.id, e.type === 'checkbox' ? null : e.value]), d: $$('details', scroll).map((e, i) => [i, e.open]), f: document.activeElement && scroll.contains(document.activeElement) ? pathOf(document.activeElement) : null, sel: document.activeElement && 'selectionStart' in document.activeElement ? document.activeElement.selectionStart : null, y: scroll.scrollTop, x: $$('.band,.tabs,.tbl', scroll).map(e => e.scrollLeft) } : null;
  scroll.innerHTML = html; R.last = html; R.lastRoute = here();
  if (keep) {
    keep.v.forEach(([id, v]) => { const e = document.getElementById(id); if (e && v !== null && !e.dataset.am) e.value = v; });
    const ds = $$('details', scroll); if (ds.length === keep.d.length) keep.d.forEach(([i, o]) => { ds[i].open = o; });
    $$('.band,.tabs,.tbl', scroll).forEach((e, i) => { e.scrollLeft = keep.x[i] || 0; });
    if (keep.f) { const e = $(keep.f, scroll); if (e) { e.focus({ preventScroll: true }); if (keep.sel !== null) try { e.setSelectionRange(keep.sel, keep.sel); } catch (_) { /* not a text field */ } } }
    scroll.scrollTop = keep.y;
  } else scroll.scrollTop = 0;
  cordUp(!same); comments(); live(); if (r.after && R.view !== 'loading' && R.view !== 'empty') r.after();
  if (!keep) { const j = jobById(here().slice(4)), b = $('.band', scroll), st = b && $$('.station', b)[!j || j.state === 'merged' ? 0 : Math.max(0, cur(j))]; if (st && b.scrollWidth > b.clientWidth) b.scrollLeft = st.offsetLeft - (b.clientWidth - st.offsetWidth) / 2; const on = $('.side [aria-current], .tabs [aria-current], .tabs [aria-pressed="true"]', scroll); if (on) on.parentElement.scrollLeft = on.offsetLeft - on.parentElement.offsetLeft - 48; }
  bar(r); paint(true);
}
function pathOf(e) { if (e.id) return '#' + CSS.escape(e.id); if (e.dataset.act) return `[data-act="${e.dataset.act}"]` + (e.dataset.x !== undefined ? `[data-x="${CSS.escape(e.dataset.x)}"]` : ''); const h = e.getAttribute('href'); return h ? `a[href="${h}"]` : null; }

const VAL = {
  step: j => { const s = j.steps && j.steps[cur(j)]; return s ? spanS((s.e || S.t) - s.s) : ''; },
  wait: j => { const s = j.steps && j.steps[cur(j)]; return s ? span(S.t - s.s) : ''; },
  cost: j => money(j.cost),
};
function live() {
  $$('[data-live]', app).forEach(e => {
    const [k, id] = e.dataset.live.split(':');
    const t = k === 'slots' ? String(JOBS.filter(j => j.state === 'running' && j.runner === 'build-02').length) : k === 'clock' ? clock(S.t) : jobById(id) ? VAL[k](jobById(id)) : '';
    if (e.textContent !== t) e.textContent = t;
  });
  $$('[data-meter]', scroll).forEach(e => { const j = jobById(e.dataset.meter); if (j) e.style.transform = `scaleX(${Math.min(1, j.cost / j.budget).toFixed(3)})`; });
}

/* The sidebar. A wide window keeps it open beside the page. A narrow one opens it over the page. */
const navMode = () => (frm.clientWidth <= 720 ? 'tabs' : R.nav), roomy = () => frm.clientWidth >= 1180, isOpen = () => (roomy() ? R.sideOpen : R.sideFloat);
function drawSide(r) {
  const mode = navMode(), on = mode === 'side' && !r.bare, open = isOpen();
  frm.dataset.nav = r.bare ? 'none' : mode; frm.dataset.side = !on ? 'none' : !open ? 'strip' : roomy() ? 'open' : 'float'; side.hidden = !on; if (!on) return;
  const h = here(), set = h.startsWith('set-'), sub = h.startsWith('pipeline-') ? 'pipelines' : h.startsWith('eval-') ? 'evals' : h === 'set-github' || h === 'set-linear' ? 'set-integrations' : h;
  const subs = k => (open ? `<ul>${SUB[k].map(s => `<li><a class="sub" href="#${s[0]}" ${s[0] === sub ? 'aria-current="page"' : ''}>${s[1]}</a></li>`).join('')}</ul>` : '');
  const item = (to, pic, word, cur, k) => `<li><a class="item" href="#${to}" ${cur ? `aria-current="${k && open ? 'true' : 'page'}"` : ''}><span class="ic">${pic}</span><span class="w">${word}</span></a>${cur && k ? subs(k) : ''}</li>`;
  const html = `<div class="post"><div class="top"><button type="button" class="item toggle" data-act="side" aria-expanded="${open}" aria-keyshortcuts="Meta+B Control+B" aria-label="Sidebar"><span class="ic">${icon('panel')}</span><span class="w tip">${open ? 'Close' : 'Open'} sidebar <kbd>⌘ B</kbd></span></button><a class="brand" href="#floor">${MARK}Jidoka</a></div>
    <a class="item new act" href="#new"><span class="ic">${icon('plus')}</span><span class="w">New job</span></a>
    <button type="button" class="item" data-act="palette"><span class="ic">${icon('search')}</span><span class="w">Search <kbd>⌘ K</kbd></span></button>
    <ul class="places">${NAV.map(n => item(n[0], icon(n[0]), n[1], r.nav === n[0], SUB[n[0]] && n[0])).join('')}</ul>
    <ul class="foot">${item(set ? h : 'set-projects', '<span class="face">ML</span>', 'Settings', set, 'settings')}</ul></div>`;
  if (side.dataset.h !== html) { const had = side.contains(document.activeElement), foc = had ? pathOf(document.activeElement) : null; side.innerHTML = html; side.dataset.h = html; if (had) ((foc && $(foc, side)) || $('.toggle', side)).focus(); }
}
function toggleSide() {
  const wide = roomy(); if (navMode() !== 'side' || route().bare) return;
  if (wide) R.sideOpen = !R.sideOpen; else R.sideFloat = !R.sideFloat;
  drawSide(route()); if (R.last && here() === 'insights') plot(); paint();
  if (calm.matches || UI.still || !app.animate) return;
  if (!wide) { if (R.sideFloat) $('.post', side).animate([{ transform: 'translateX(-160px)' }, { transform: 'none' }], { duration: 180, easing: 'cubic-bezier(0.2, 0, 0, 1)' }); return; }
  frm.classList.add('sliding'); const a = app.animate([{ transform: `translateX(${R.sideOpen ? -160 : 160}px)` }, { transform: 'none' }], { duration: 280, easing: 'cubic-bezier(0.2, 0, 0, 1)' }), end = () => { if (app.getAnimations().every(x => x.playState !== 'running')) frm.classList.remove('sliding'); };
  a.onfinish = end; a.oncancel = end;
}

/* Rail, cord and line bar */
function drawRail(r) {
  drawSide(r);
  rail.hidden = !!r.bare && !r.site; $('#tabbar').hidden = !!r.bare;
  if (r.site) { const h = siteRail(); if (rail.dataset.h !== h) { rail.innerHTML = h; rail.dataset.h = h; } cordUp(); }
  if (r.bare) return;
  const w = mine(), f = stopped(), n = w.length + f.length, empty = R.view === 'empty', st = empty || !n ? '' : f.length ? 'stop' : 'wait', num = empty ? 0 : n;
  const links = NAV.map(x => `<a href="#${x[0]}" ${r.nav === x[0] ? 'aria-current="page"' : ''}>${x[1]}</a>`).join('');
  const run = JOBS.filter(j => j.state === 'running' && !j.parked).length;
  const html = `${navMode() === 'side' ? '<div class="beam"></div>' : `<div class="rail"><a class="brand" href="#floor">${MARK}Jidoka</a><nav aria-label="Main">${links}</nav>
    <button type="button" class="tool" data-act="palette" aria-label="Search">${icon('search')}<span class="w">Search</span><kbd>⌘ K</kbd></button>
    <a class="tool new act" href="#new" aria-label="New job">${icon('plus')}<span class="w">New job</span></a>
    <a class="face" href="#set-account" aria-label="Settings and my account">ML</a></div>`}
    ${S.held ? `<div class="linebar"><strong>The line is stopped</strong><span>${esc(S.heldBy)} stopped it at ${clock(S.heldAt)}. ${run ? `${count(run, 'step', 'steps')} still ${run === 1 ? 'runs' : 'run'}, then nothing new starts.` : 'No step runs, and nothing new starts.'}</span><button type="button" class="btn sm act" data-act="pull">Start the line</button></div>` : ''}
    ${R.view === 'error' ? `<div class="failbar"><strong>Jidoka does not answer</strong><span>This is what the page knew at ${clock(S.t)}. Runners go on with their steps.</span><button type="button" class="btn sm" data-act="retry">Try again</button></div>` : ''}
    <button type="button" class="cord" id="cord" data-s="${st}" aria-expanded="${R.pop}" aria-label="The cord: ${num ? count(num, 'job needs', 'jobs need') + ' you' : 'nothing needs you'}. Press for the list. Drag down to ${S.held ? 'start' : 'stop'} the line."><svg viewBox="0 0 56 320" aria-hidden="true"><path class="rope" d="M42 -120V282A14 14 0 0 1 14 282V276"/></svg><svg viewBox="0 0 56 320" aria-hidden="true"><circle class="ball" cx="14" cy="274" r="13"/><text x="14" y="279">${num}</text></svg></button><span class="cordhint" hidden></span>
    ${R.pop ? `<section class="cordpop" aria-label="What needs you"><h2>${num ? (S.held ? 'The line is stopped' : count(num, 'job needs you', 'jobs need you')) : 'Nothing needs you'}</h2>${num ? `<ul>${f.concat(w).map(j => `<li><a href="#job-${j.id}">${glyph(STATE[j.state][0])}<span><strong>${esc(j.title)}</strong><br><span class="small quiet">${STATE[j.state][1]}${j.state === 'failed' ? ' at ' + j.steps[cur(j)].n : ''}</span></span></a></li>`).join('')}</ul>` : ''}<p class="small quiet">Stop the line when something is wrong with all of the work. Each running step ends first, and nothing new starts.</p><div class="row act"><button type="button" class="btn sm ${S.held ? 'main' : 'danger'}" data-act="pull">${S.held ? 'Start the line' : 'Stop the line'}</button><span class="tiny quiet">or pull the cord</span></div></section>` : ''}`;
  if (rail.dataset.h !== html) { const foc = rail.contains(document.activeElement) ? pathOf(document.activeElement) : null; rail.innerHTML = html; rail.dataset.h = html; if (foc) $(foc, rail)?.focus(); }
  const t = $('#tabbar'); if (t.dataset.h !== links) { t.innerHTML = links; t.dataset.h = links; }
  cordUp();
}
function endDrag(e) {
  const d = R.drag; if (!d) return; R.drag = null;
  const c = $('#cord'); c.classList.remove('drag'); c.style.removeProperty('--dy'); $('.cordhint', rail).hidden = true;
  if (d.dy > 56 && e.type === 'pointerup') { R.pop = false; pull('mlindqvist'); render(true); }
  else if (R.dirty) render(true);
}
rail.addEventListener('pointerdown', e => {
  const c = e.target.closest('.cord'); if (!c || e.button) return;
  c.setPointerCapture(e.pointerId); R.drag = { y: e.clientY, dy: 0, far: 0 }; c.classList.add('drag');
});
rail.addEventListener('pointermove', e => {
  if (!R.drag || R.role === 'Viewer') return; const raw = Math.max(0, e.clientY - R.drag.y), dy = raw < 64 ? raw : 64 + (raw - 64) * 0.25;
  R.drag.dy = raw; R.drag.far = Math.max(R.drag.far, raw); $('.cord', rail).style.setProperty('--dy', dy + 'px');
  const h = $('.cordhint', rail); h.hidden = raw < 8; h.textContent = raw > 56 ? (S.held ? 'Let go to start the line' : 'Let go to stop the line') : 'Pull further';
});
rail.addEventListener('pointerup', e => { const far = R.drag ? R.drag.far : 0; endDrag(e); R.dragged = far > 5; });
rail.addEventListener('pointercancel', endDrag);

/* Messages and dialogs */
let msgT;
function say(text, to, word) { msg.innerHTML = `<span>${esc(text)}</span>${to ? `<a href="#${to}">${esc(word)}</a>` : ''}`; msg.hidden = false; clearTimeout(msgT); msgT = setTimeout(() => { msg.hidden = true; }, 6000); }
let back = null;
function open(html, wide) {
  back = document.activeElement && document.activeElement !== document.body ? pathOf(document.activeElement) : null;
  over.innerHTML = `<div class="over" data-act="scrim"><div class="dialog ${wide || ''}" role="dialog" aria-modal="true" aria-labelledby="dh">${html}</div></div>`;
  scroll.inert = rail.inert = side.inert = true; (over.querySelector('input,textarea,select') || over.querySelector('button')).focus();
}
function close() { if (!over.firstChild) return; over.innerHTML = ''; scroll.inert = rail.inert = side.inert = false; if (back) $(back, frm)?.focus(); back = null; }
const dialog = (h, body, wide) => open(`<header><h2 id="dh">${h}</h2><button type="button" class="iconbtn" data-act="close" aria-label="Close">${icon('x')}</button></header><div class="in">${body}</div>`, wide);
const field = (id, label, val, o = {}) => `<div class="field"><label for="${id}">${label}</label>${o.area ? `<textarea class="input" id="${id}" placeholder="${esc(o.ph || '')}">${esc(val || '')}</textarea>` : `<input class="input ${o.num ? 'num' : ''}" id="${id}" value="${esc(val || '')}" placeholder="${esc(o.ph || '')}" autocomplete="off">`}<small>${o.hint || ''}</small></div>`;
const send = (word, form, x) => `<div class="row"><button type="button" class="btn main" data-act="${form}" data-x="${esc(x || '')}">${word}</button><button type="button" class="btn" data-act="close">Close</button></div>`;
const val = id => (document.getElementById(id) || {}).value?.trim() || '';
function need(id, text) {
  if (val(id)) return true;
  const e = document.getElementById(id), f = e.closest('.field') || e.parentElement; e.setAttribute('aria-invalid', 'true'); f.classList.add('field', 'bad');
  let s = $('small', f); if (!s) { s = document.createElement('small'); f.append(s); } s.textContent = text; s.id = id + '-e'; e.setAttribute('aria-describedby', s.id); e.focus(); return false;
}
const go = h => { if (here() === h) render(true); else location.hash = h; };
const cut = j => { j.state = 'cut'; j.failAt = S.t; bump('cut'); render(true); };

/* Comments on lines of a diff */
UI.cm = {}; UI.cmOpen = null;
function comments() {
  $$('.cm', scroll).forEach(b => {
    const k = b.dataset.for, list = UI.cm[k] || [], o = UI.cmOpen && UI.cmOpen.k === k ? UI.cmOpen.n : null;
    b.innerHTML = list.map(c => `<p class="note"><strong>Line ${esc(c.n)}</strong> ${esc(c.t)}</p>`).join('') + (o ? `<div class="stack" style="gap:var(--space-2)"><label for="cmt">Comment on line ${esc(o)}</label><textarea class="input" id="cmt"></textarea><div class="row">${btn('Add comment', 'addcm', { c: 'sm main' })}${btn('Close', 'closecm', { c: 'sm' })}</div></div>` : '');
  });
}

/* Search */
const PAL = { q: '', i: 0 };
function palItems() {
  const q = PAL.q.toLowerCase(), hit = t => !q || t.toLowerCase().includes(q);
  const jobs = JOBS.concat(MORE, DONE).filter(j => hit(j.title + ' ' + j.id)).slice(0, q ? 6 : 4).map(j => [glyph(STATE[j.state][0]), j.title, STATE[j.state][1], 'job-' + j.id]);
  const pages = FLAT.filter(f => !f[0].startsWith('job-') && !['site', 'signin', 'motion', 'parts', 'reasons', 'pipeline-schema-change'].includes(f[0]) && hit(f[1])).slice(0, q ? 6 : 5).map(f => ['', f[1], f[0].startsWith('set-') ? 'Settings' : 'Page', f[0]]);
  const acts = R.role === 'Viewer' ? [] : [['', S.held ? 'Start the line' : 'Stop the line', 'Action', '!pull']].filter(a => hit(a[1]));
  return jobs.concat(pages, acts);
}
function palette() {
  PAL.q = ''; PAL.i = 0;
  open(`<h2 class="sr" id="dh">Search</h2><div class="pal"><button type="button" class="iconbtn" data-act="close" aria-label="Close search">${icon('x')}</button><label class="sr" for="palq">Search jobs, pages and actions</label><input id="palq" role="combobox" aria-expanded="true" aria-controls="pall" autocomplete="off" placeholder="Search jobs, pages and actions"><ul id="pall" role="listbox" aria-label="Results"></ul></div>`);
  palList();
}
function palList() {
  const it = palItems(); PAL.i = Math.max(0, Math.min(PAL.i, it.length - 1));
  $('#pall').innerHTML = it.length ? it.map((x, i) => `<li role="option" id="p${i}" aria-selected="${i === PAL.i}" data-act="pick" data-x="${x[3]}"><span>${x[0]}</span><span>${esc(x[1])}</span><span class="quiet">${x[2]}</span></li>`).join('') : `<li><span></span><span class="quiet">Nothing matches “${esc(PAL.q)}”</span></li>`;
  $('#palq').setAttribute('aria-activedescendant', 'p' + PAL.i); $('#p' + PAL.i)?.scrollIntoView({ block: 'nearest' });
}
function pick(x) { close(); if (x === '!pull') { pull('mlindqvist'); render(true); } else go(x); }

/* What a press does. Each entry gets the value of data-x and the element. */
const SHORT = t => { const s = t.split(/[.\n]/)[0].trim(); return s.length > 84 ? s.slice(0, 82) + '…' : s; };
const autoDialog = (a, name) => dialog(a.n ? 'Edit ' + esc(a.n) : 'New automation', `${field('an', 'Name', a.n, { ph: 'remove-old-flags' })}${field('ap', 'What should the job do?', a.p, { area: 1, ph: 'Remove feature flags that have been on for 30 days.' })}<div class="half" style="gap:var(--space-4)">${select('ar', 'Project', REPOS, 'harbor/' + (a.repo || 'api'))}${select('aq', 'Pipeline', Object.keys(PIPES), a.pipe || 'default')}</div>${select('aw', 'When', ['Every day at 02:30', 'Monday to Friday at 09:00', 'Monday at 09:00', 'Every 6 hours, Monday to Friday', 'Only when a person starts it'], a.when || 'Monday to Friday at 09:00')}${send('Save automation', 'savea', name || '')}`);
const AT = { 'Every day at 02:30': [2.5], 'Monday to Friday at 09:00': [9], 'Monday at 09:00': [9], 'Every 6 hours, Monday to Friday': [0.25, 6.25, 12.25, 18.25], 'Only when a person starts it': [] };
const ACT = {
  outside: () => say('In the app, this opens another site or a form of that site.'),
  none: () => {}, close, palette, pick,
  scrim: (x, el, e) => { if (e.target === el) close(); },
  jv: x => { UI.jv = x; UI.sel = -1; render(true); },
  clearjobs: () => { UI.jq = ''; UI.jr = 'All projects'; UI.jv = 'all'; R.lastRoute = ''; render(true); },
  step: x => { const [id, i] = x.split(':'); UI.step[id] = +i; render(true); },
  tab: x => { const [id, t] = x.split(':'); UI.tab[id] = t; render(true); },
  comment: x => { const [k, n] = x.split(':'); UI.cmOpen = { k, n }; comments(); $('#cmt').focus(); },
  addcm: () => { if (!need('cmt', 'Write a comment first')) return; const o = UI.cmOpen; (UI.cm[o.k] = UI.cm[o.k] || []).push({ n: o.n, t: val('cmt') }); UI.cmOpen = null; comments(); say('Comment added. The agent reads it when you send the job back.'); },
  closecm: () => { UI.cmOpen = null; comments(); },
  approve: x => { const j = jobById(x); tie(j); render(true); say(j.steps[cur(j)] ? `Approved. The job runs ${j.steps[cur(j)].n} now.` : 'Approved.', 'floor', 'See the floor'); },
  mergepr: x => { const j = jobById(x); merge(j, 'mlindqvist'); render(true); say(`#${j.pr} is merged.`, 'floor', 'See the cloth'); },
  sendback: x => { if (!need('why-' + x, 'Say what must change, so that the agent can act on it')) return; const j = jobById(x); again(j, 1); delete UI.step[x]; render(true); say('Sent back. Run ' + j.runs + ' starts from implement with your note.'); },
  deny: x => { if (!need('why-' + x, 'Give a reason. The job keeps it.')) return; const j = jobById(x); cut(j); say('Closed. The job is cancelled, and its branch stays.'); },
  rerun: x => { const [id, k] = x.split(':'), j = jobById(id); if (j.over) j.budget = parseFloat(val('bud').replace('$', '')) || 16; again(j, +k); delete UI.step[id]; render(true); say(`Run ${j.runs} starts at ${j.steps[+k].n}.`, 'floor', 'See the floor'); },
  reply: x => dialog(jobById(x).state === 'running' ? 'Send a note to the agent' : 'Ask for a change', `${field('rp', 'What should it do?', '', { area: 1, ph: 'Keep the exact time in the test.' })}<p class="small quiet">${jobById(x).state === 'running' ? 'The run that goes on now does not see the note. When it ends, the job runs again and the agent reads it.' : 'The job runs again on the same branch, and updates the same pull request.'}</p>${send('Send', 'sendreply', x)}`),
  sendreply: x => { if (!need('rp', 'Write a note first')) return; const t = val('rp'), j = jobById(x); close(); if (j.state === 'running') { render(true); say('Kept for the next run.'); } else { again(j, 1); render(true); say('Sent. Run ' + j.runs + ' starts from implement.'); } },
  cancel: x => dialog('Cancel this job?', `<p>The step that runs stops now, and its work stays at the last checkpoint. ${jobById(x).pr ? 'The pull request stays open.' : 'No pull request exists yet.'}</p><div class="row"><button type="button" class="btn danger" data-act="docancel" data-x="${x}">Cancel job</button><button type="button" class="btn" data-act="close">Keep it</button></div>`),
  docancel: x => { const j = jobById(x); close(); if (cur(j) < 0) j.steps[0].s = S.t; cut(j); },
  fork: x => { const j = jobById(x); dialog('Fork this job', `<p>A fork does the same work again with one thing changed. You compare the two, and keep one.</p>${select('fm', 'Model for implement', ['sonnet', 'opus', 'haiku'], 'sonnet')}${field('fp', 'Prompt', j.title, { area: 1 })}${send('Start fork', 'dofork', x)}`); },
  dofork: x => { const j = jobById(x), n = cast(SHORT(val('fp') || j.title), j.repo.split('/')[1], PIPES[j.pipe] ? j.pipe : 'default', { by: 'mlindqvist', src: 'a fork of j_' + x, risk: 'medium' }); close(); go('job-' + n.id); },
  saveauto: () => autoDialog({ p: val('np'), repo: val('nr').split('/')[1], pipe: val('npipe') }),
  editauto: x => autoDialog(AUTOS.find(a => a.n === x) || {}, x),
  savea: x => { if (!need('an', 'Give it a name') || !need('ap', 'Say what the job should do')) return; const a = AUTOS.find(b => b.n === x) || { last: 'none', lastw: 'Never ran', on: true }, w = val('aw'); Object.assign(a, { n: val('an').toLowerCase().replace(/[^a-z0-9]+/g, '-'), p: val('ap'), repo: val('ar').split('/')[1], pipe: val('aq'), when: w, at: AT[w] }); if (!AUTOS.includes(a)) AUTOS.unshift(a); close(); go('automations'); say('Saved ' + a.n + '.'); },
  runauto: x => { const a = AUTOS.find(b => b.n === x), j = cast(SHORT(a.p), a.repo, a.pipe, { by: a.n, src: 'Automation' }); say('Started j_' + j.id + '.', 'job-' + j.id, 'Open the job'); },
  outcome: x => { siteOutcome(x, true); render(true); },
  enter: () => { UI.badtoken = 0; go('floor'); }, signout: () => go('signin'),
  fdiff: () => dialog('2 files changed', file('f1', 'agents/implement.md', 2, 1, [[11, ' ', 'Do the work in the prompt.'], [12, '-', 'Add tests for what you change.'], [12, '+', 'Write a test that fails first, then make it pass.'], [13, '+', 'Say in the pull request which test that is.']], true) + file('f2', 'prompts/merge-policy.md', 1, 0, [[24, '+', 'A change to a config file is medium risk.']], true) + `<div class="row act">${btn('Make live', 'reload', { c: 'main' })}${btn('Close', 'close')}</div>`, 'wide'),
  reload: () => { UI.reloaded = S.t; close(); render(true); say('The changed files are live.'); },
  runeval: () => dialog('Replay past jobs', `<p>Jidoka runs finished jobs again with your changed files, and compares the results.</p>${select('en', 'Jobs to replay', ['10', '20', '30'], '20')}${select('et', 'Trials of each job', ['1', '3'], '1')}<p class="small" id="ecost"></p>${send('Start eval', 'doeval')}`) || ecost(),
  doeval: () => { const n = +val('en'); EVALS.unshift({ id: (0x9c00000 + Math.floor(Math.random() * 0xfffff)).toString(16), what: 'The two changed files', by: 'mlindqvist', when: 'Now', jobs: n, ended: 1, n: 1, live: [1, 1, 1150, 2.8], cand: [1, 1, 1310, 3.1] }); close(); go('evals'); R.last = ''; render(true); say('The eval started. A result arrives with each replay.'); },
  inspect: x => { UI.inspect = +x; render(true); },
  copy: async (x, el) => { let ok = true; try { await navigator.clipboard.writeText(x); } catch (_) { ok = false; } if (ok) { el.lastChild.textContent = 'Copied'; } else say('Your browser did not allow the copy. Select the text and copy it.'); },
  connect: () => dialog('Connect a runner', `${field('rn', 'Name', 'build-03')}${select('rk', 'Where do steps run?', ['In a Docker container', 'In a gVisor sandbox', 'On the machine, with the sandbox', 'On the machine, no sandbox'], 'In a Docker container')}<p class="note" id="rlimit"></p><div class="field"><span class="label">1. Make a token here, on the control plane</span><pre class="log" id="rmake" tabindex="0"></pre></div><div class="field"><span class="label">2. Save it on the machine, and write runner.yaml there</span><pre class="log" id="rcmd" tabindex="0"></pre></div><div class="field"><span class="label">3. Check the runner, then start it</span><pre class="log" tabindex="0">jidoka runner check --repo harbor/api\njidoka runner start</pre></div><div class="row"><button type="button" class="btn main" data-act="copy" id="rcopy">${icon('copy')}<span>Copy runner.yaml</span></button>${btn('Close', 'close')}</div>`) || rcmd(),
  days: x => { UI.days = +x; render(true); }, astable: () => { UI.table = !UI.table; render(true); },
  invite: () => dialog('Invite a person', `${field('iw', 'GitHub name or email', '', { ph: 'octocat' })}${select('ir', 'Role', ['Member', 'Viewer', 'Admin'], 'Member')}<p class="small quiet">The invite is a link that works once, for 7 days. Jidoka sends no email, so you pass it on.</p>${send('Create invite', 'doinvite')}`),
  doinvite: () => { if (!need('iw', 'Write a GitHub name or an email')) return; UI.invites.unshift([val('iw'), val('ir') + ', made now, ends 8 June']); close(); render(true); say('Invite created. In the app, you copy its link here.'); },
  withdraw: x => { UI.invites.splice(+x, 1); render(true); }, endsession: () => { UI.oneSession = true; render(true); },
  newtoken: () => dialog('Create a token', `${field('tn', 'Name', '', { ph: 'release-bot' })}${select('tk', 'What may it do?', ['Read', 'Run', 'Runner'], 'Read')}<p class="small quiet">Read sees jobs and figures. Run also starts jobs and answers gates. Runner takes work.</p>${send('Create token', 'dotoken')}`),
  dotoken: () => { if (!need('tn', 'Give the token a name')) return; const k = val('tk'); TOKENS.unshift([val('tn'), k, { Read: 'Reads jobs and figures', Run: 'Starts jobs, answers gates, reads', Runner: 'Takes work and reports on its own runs' }[k], 'never']); UI.reveal = 'sample-token-not-a-real-secret'; close(); render(true); $('[data-act="copy"]', scroll)?.focus(); },
  revoke: x => { UI.revoke = x; render(true); }, revoked: x => { TOKENS.splice(TOKENS.findIndex(t => t[0] === x), 1); UI.revoke = ''; render(true); say(x + ' is revoked.'); },
  doam: x => { AM[x] = true; close(); R.last = ''; render(true); say('Auto-merge is on for harbor/' + x + '.'); },
  play: x => { PLAY[x] = performance.now(); }, playall: () => { DEMOS.forEach((d, i) => { if (!d.loop) PLAY[i] = performance.now() + (i - 1) * 520; }); },
  pull: () => { R.pop = false; pull('mlindqvist'); render(true); }, retry: () => { R.view = 'full'; render(true); say('Jidoka answers again.'); },
  /* Review bar */
  panel: x => { R.panel = R.panel === x ? '' : x; bar(route()); if (R.panel) $('#' + R.panel).querySelector('a,button').focus(); },
  prev: () => jump(-1), next: () => jump(1),
  phone: () => { R.phone = !R.phone; $('#stage').classList.toggle('phone', R.phone); bar(route()); route().after?.(); paint(true); },
  theme: () => { const dark = document.documentElement.dataset.theme ? document.documentElement.dataset.theme === 'dark' : matchMedia('(prefers-color-scheme: dark)').matches; document.documentElement.dataset.theme = dark ? 'light' : 'dark'; readInk(); bar(route()); paint(true); },
  side: toggleSide,
  opts: () => { R.opts = !R.opts; bar(route()); },
  pause: () => { R.paused = !R.paused; bar(route()); },
  make: x => {
    R.panel = ''; R.view = 'full'; if (S.held && x !== 'pull') pull('mlindqvist'); go('floor'); scroll.scrollTop = 0;
    setTimeout(() => {
      const run = JOBS.find(j => j.state === 'running') || JOBS.find(j => j.state === 'ci');
      if (x === 'break') { const j = run || cast(POOL[0], 'api', 'default', {}); if (j.state === 'queued') { j.start = S.t; j.steps[0].s = S.t; } j.state = 'failed'; j.failAt = S.t; fx(j, 'snap'); bump('fail'); }
      if (x === 'wait') { S.nextId++; const j = mk((0x7b00 + 29 * S.nextId).toString(16), 'Add a currency column to every order', 'api', 'schema-change', 'gate', S.t - 13.2, [0.2, 10, 3, null], { by: 'jchen', cost: 1.9, runner: 'build-02', risk: 'high' }); JOBS.push(j); fx(j, 'slack'); bump('gate'); }
      if (x === 'merge') { const j = JOBS.find(q => q.state === 'ci') || run; if (j) { j.pr = j.pr || 2057 + S.nextId++; merge(j, 'Jidoka'); } $('.cloth', scroll)?.scrollIntoView({ block: 'center' }); }
      if (x === 'pull') pull('mlindqvist');
      render(true);
    }, 250);
  },
  badtoken: () => { go('signin'); setTimeout(() => { UI.badtoken = performance.now(); render(true); }, 120); },
  first: () => { go('floor'); setTimeout(() => { R.view = 'empty'; render(true); }, 60); },
  search: () => { R.panel = ''; go('floor'); setTimeout(palette, 60); },
};
function jump(d) { const h = here(), i = FLAT.findIndex(f => f[0] === h || (f[0] === 'evals' && h.startsWith('eval-')) || (f[0].startsWith('pipeline-') && h.startsWith('pipeline-'))), n = FLAT[(Math.max(0, i) + d + FLAT.length) % FLAT.length][0]; if (n.startsWith('job-')) restore(n.slice(4)); go(n); }
function ecost() { const n = +val('en') * +val('et'); $('#ecost').textContent = `About ${money(n * 3.2)} for ${n} replays, from the median of $3.20 for each.`; }
function rcmd() {
  const k = val('rk'), n = val('rn') || 'build-03', block = { 'In a Docker container': 'docker:\n  image: ghcr.io/leonberner/jidoka-runner:latest', 'In a gVisor sandbox': 'docker:\n  image: ghcr.io/leonberner/jidoka-runner:latest\n  runtime: runsc', 'On the machine, with the sandbox': 'sandbox:\n  enabled: true', 'On the machine, no sandbox': '' }[k];
  const make = `jidoka token create ${n} --runner`, yaml = `control_plane: https://jidoka.harbor.example\ntoken_file: .jidoka/runner.token\nslots: 2${block ? '\n' + block : ''}`;
  $('#rmake').textContent = make; $('#rcmd').textContent = yaml; $('#rcopy').dataset.x = yaml;
  const l = $('#rlimit'), bad = k === 'On the machine, no sandbox'; l.className = 'note' + (bad ? ' wait' : ''); l.textContent = bad ? RUNNERS[2].limit : k === 'On the machine, with the sandbox' ? RUNNERS[1].limit : RUNNERS[0].limit;
}

/* Events */
document.addEventListener('click', e => {
  if (over.firstChild && e.target === frm) { close(); return; }
  if (R.sideFloat && !e.target.closest('#side')) { R.sideFloat = false; drawSide(route()); }
  if (e.target.closest('.cord')) { if (R.dragged) { R.dragged = false; return; } R.pop = !R.pop; render(true); return; }
  const ln = !e.target.closest('button') && !getSelection().toString() && e.target.closest('.diff > div'); if (ln) { $('button', ln).click(); return; }
  const a = e.target.closest('[data-act]');
  if (a) { if (a.tagName === 'A') e.preventDefault(); if (ACT[a.dataset.act]) ACT[a.dataset.act](a.dataset.x, a, e); return; }
  const l = e.target.closest('a[href^="#"]');
  if (l) { const h = l.getAttribute('href').slice(1); if (l.closest('#index') && h.startsWith('job-')) restore(h.slice(4)); if (h === here()) { R.view = 'full'; closeAll(); render(true); } return; }
  const h = e.target.closest('[data-hold]'); if (h && e.detail === 0) { if (h.dataset.sure) hold(h); else { h.dataset.sure = 1; $('.lbl span', h).textContent = 'Press again to confirm'; } return; }
  if (R.pop && !e.target.closest('.cordpop')) { R.pop = false; render(true); }
  const t = e.target.closest('tr[data-go]'); if (t && !getSelection().toString()) go(t.dataset.go);
});
function closeAll() { R.pop = false; R.panel = ''; close(); }
addEventListener('hashchange', () => { closeAll(); R.sideFloat = false; R.view = 'full'; UI.sel = -1; UI.inspect = 1; UI.cmOpen = null; UI.reveal = ''; UI.revoke = ''; render(true); $('h1', scroll)?.focus({ preventScroll: true }); });

/* Hold to approve */
function hold(b) { R.hold = null; b.classList.remove('on'); ACT[b.dataset.hold](b.dataset.x); }
function press(b) { if (R.hold) return; b.classList.add('on'); R.hold = setTimeout(() => hold(b), 800); }
function lift() {
  if (!R.hold) return; clearTimeout(R.hold); R.hold = null; $$('.hold.on').forEach(b => { b.classList.remove('on'); UI.early = b.dataset.x; });
  render(true);
}
document.addEventListener('pointerdown', e => { const b = e.target.closest('[data-hold]'); if (b && !e.button) press(b); });
['pointerup', 'pointercancel', 'blur'].forEach(n => addEventListener(n, lift));
document.addEventListener('pointermove', e => { if (R.hold && e.pointerType !== 'mouse' && document.elementFromPoint(e.clientX, e.clientY)?.closest('[data-hold]') === null) lift(); });
document.addEventListener('contextmenu', e => { if (e.target.closest('[data-hold]')) e.preventDefault(); });

document.addEventListener('keydown', e => {
  const b = e.target.closest && e.target.closest('[data-hold]');
  if (b && (e.key === ' ' || e.key === 'Enter')) { e.preventDefault(); if (!e.repeat) press(b); return; }
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') { e.preventDefault(); if (over.firstChild) close(); else if (!route().bare) palette(); return; }
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'b' && navMode() === 'side') { e.preventDefault(); if (!over.firstChild) toggleSide(); return; }
  if (e.key === 'Escape') { if (over.firstChild) close(); else if (R.sideFloat) { toggleSide(); $('.toggle', side).focus(); } else if (R.pop) { R.pop = false; render(true); $('#cord').focus(); } else if (R.panel) { const p = R.panel; R.panel = ''; bar(route()); $(`[data-act="panel"][data-x="${p}"]`).focus(); } return; }
  if (over.firstChild) {
    if (e.target.id === 'palq') { if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); PAL.i += e.key === 'ArrowDown' ? 1 : -1; palList(); } if (e.key === 'Enter') { const it = palItems()[PAL.i]; if (it) pick(it[3]); } }
    if (e.key === 'Tab') { const f = $$('a[href],button:not(:disabled),input,select,textarea,[tabindex="0"]', over), i = f.indexOf(document.activeElement); if (e.shiftKey ? i <= 0 : i === f.length - 1) { e.preventDefault(); f[e.shiftKey ? f.length - 1 : 0].focus(); } }
    return;
  }
  if (e.target.id === 'np' && e.key === 'Enter' && (e.metaKey || e.ctrlKey)) { e.target.form.requestSubmit(); return; }
  if (e.target.id === 'plot') { const n = UI.days; if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') { e.preventDefault(); UI.at = Math.max(0, Math.min(n - 1, (UI.at ?? n) + (e.key === 'ArrowRight' ? 1 : -1))); plot(UI.at); } return; }
  if (/INPUT|TEXTAREA|SELECT/.test(e.target.tagName) || e.metaKey || e.ctrlKey || e.altKey) return;
  if (here() === 'jobs' && 'jk'.includes(e.key)) { const n = jobRows().length; UI.sel = Math.max(0, Math.min(n - 1, UI.sel + (e.key === 'j' ? 1 : -1))); render(true); $('tr.sel', scroll)?.scrollIntoView({ block: 'nearest' }); }
  if (here() === 'jobs' && e.key === 'Enter' && UI.sel >= 0 && !e.target.closest('a,button')) { const j = jobRows()[UI.sel]; if (j) go('job-' + j.id); }
});
document.addEventListener('keyup', e => { if (e.key === ' ' || e.key === 'Enter') lift(); });

document.addEventListener('input', e => {
  const t = e.target;
  if (t.id === 'jq') { UI.jq = t.value; UI.sel = -1; render(true); }
  if (t.id === 'np') { UI.draft.prompt = t.value; R.last = scroll.innerHTML; }
  if (t.id === 'palq') { PAL.q = t.value; PAL.i = 0; palList(); }
  if (t.id === 'rn') rcmd();
  if (t.getAttribute('aria-invalid') && t.value.trim() && t.id !== 'pb') { t.removeAttribute('aria-invalid'); const f = t.closest('.bad'); if (f) { f.classList.remove('bad'); const s = $('small', f); if (s) s.textContent = ''; } }
});
document.addEventListener('change', e => {
  const t = e.target;
  if (t.id === 'jr') { UI.jr = t.value; render(true); }
  if (t.id === 'nr' || t.id === 'npipe') { UI.draft[t.id === 'nr' ? 'repo' : 'pipe'] = t.value; render(true); }
  if (t.id === 'en' || t.id === 'et') ecost();
  if (t.id === 'rk') rcmd();
  if (t.id === 'still') { UI.still = t.checked; render(true); paint(true); }
  if (t.id === 'rv-state') { R.view = t.value.toLowerCase(); render(true); t.focus(); }
  if (t.id === 'rv-role') { R.role = t.value; render(true); t.focus(); }
  if (t.id.startsWith('r-')) say('Role changed. It counts from the next request.');
  if (t.dataset.am) {
    const p = t.dataset.am; if (!t.checked) { AM[p] = false; render(true); say('Auto-merge is off for harbor/' + p + '. A person merges.'); return; }
    t.checked = false; dialog(`Let Jidoka merge in harbor/${p}?`, `<p>Jidoka then merges a change when the merge gate rates it low risk and every check passes. No person reads it first.</p><p class="note wait">In 30 days, people agreed with the merge gate on 9 of 12 changes in this project. Once, a person changed what it had approved.</p><p class="small quiet">The merge gate is an agent, so treat its rating as judgment.</p>${send('Turn on auto-merge', 'doam', p)}`);
  }
});
document.addEventListener('focusout', () => setTimeout(() => { if (R.dirty && !R.hold && !R.drag) render(); }, 0));
document.addEventListener('submit', e => {
  e.preventDefault(); const f = e.target.dataset.form;
  if (f === 'cast') { if (!need('cast-p', 'Write what should change')) return; const o = val('cast-o'), j = cast(SHORT(val('cast-p')), val('cast-r').split('/')[1], 'default', { by: 'mlindqvist', src: 'Web', fail: o.startsWith('stops') ? 'check' : null, risk: o.startsWith('gets') ? 'medium' : 'low', quick: true }); $('#cast-p').value = ''; render(true); say('Started j_' + j.id + '.', 'job-' + j.id, 'Open the job'); }
  if (f === 'new') { if (!need('np', 'Write what should change')) return; const j = cast(SHORT(val('np')), val('nr').split('/')[1], val('npipe'), { by: 'mlindqvist', src: 'Web' }); UI.draft = {}; go('job-' + j.id); }
  if (f === 'token') { UI.badtoken = performance.now(); R.last = ''; render(true); $('#tok').focus(); }
});
scroll.addEventListener('toggle', e => {
  const d = e.target; if (!d.dataset || !d.dataset.file || !d.open) return; const m = here().match(/^job-(\w+)$/); if (!m || !d.closest('.ask')) return;
  (UI.seen[m[1]] = UI.seen[m[1]] || new Set()).add(d.dataset.file); const s = $('[data-seen]', scroll); if (s) s.textContent = `You opened ${UI.seen[m[1]].size} of ${s.dataset.seen} files.`; R.last = route().html();
}, true);
/* On a phone the cord moves with the page, one pixel for one pixel, for the first 16, and then hangs there. */
let up = 0;
function cordUp(drop) {
  if (R.drag) return;
  const dock = app.clientWidth <= 720 && !$('.linebar, .failbar', rail), was = up, c = $('#cord');
  up = dock ? Math.max(0, Math.min(16, scroll.scrollTop)) : 0;
  app.style.setProperty('--up', up + 'px');
  if (drop === true && c && was - up > 8 && !calm.matches && !UI.still) c.animate([{ transform: `translateY(${-was}px)` }, { transform: `translateY(${-up}px)` }], { duration: 280, easing: 'cubic-bezier(0.2, 0, 0, 1)' });
}
scroll.addEventListener('scroll', cordUp, { passive: true });
const scrub = e => { const p = e.target.closest && e.target.closest('#plot'); if (!p) { if (UI.hov) { UI.hov = 0; plot(); } return; } const r = p.getBoundingClientRect(), i = Math.floor((e.clientX - r.left - 26) / ((r.width - 26) / UI.days)); if (i !== UI.at || !UI.hov) { UI.at = i; UI.hov = 1; plot(i >= 0 && i < UI.days ? i : -1); } };
['pointermove', 'pointerdown'].forEach(n => scroll.addEventListener(n, scrub));
scroll.addEventListener('pointerleave', e => { if (e.pointerType === 'mouse' && UI.hov) { UI.hov = 0; plot(); } });

/* The review bar */
function bar(r) {
  const h = here(), i = FLAT.findIndex(f => f[0] === h), dark = (document.documentElement.dataset.theme || (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light')) === 'dark';
  const opts = (id, label, list, v) => `<label for="${id}">${label}<select class="input" id="${id}">${list.map(o => `<option ${o.toLowerCase() === v.toLowerCase() ? 'selected' : ''}>${o}</option>`).join('')}</select></label>`;
  const states = ['Full', 'Loading'].concat(r.empty ? ['Empty'] : [], ['Error']);
  const html = `<button type="button" class="btn sm main" data-act="panel" data-x="index" aria-expanded="${R.panel === 'index'}">All views</button><button type="button" class="iconbtn" data-act="prev" aria-label="Previous view">${icon('chev', 'flip')}</button><button type="button" class="iconbtn" data-act="next" aria-label="Next view">${icon('chev')}</button><span class="here">${esc(i >= 0 ? FLAT[i][1] : SHORT(r.title))}</span><button type="button" class="btn sm opts" data-act="opts" aria-expanded="${!!R.opts}">${R.opts ? 'Fewer' : 'Options'}</button>
    ${r.bare ? '' : opts('rv-state', 'State', states, R.view) + opts('rv-role', 'Role', ['Admin', 'Viewer'], R.role)}<button type="button" class="btn sm wide" data-act="phone" aria-pressed="${R.phone}">${R.phone ? 'Show desktop' : 'Show phone'}</button><button type="button" class="btn sm" data-act="theme">${dark ? 'Show light' : 'Show dark'}</button><button type="button" class="btn sm" data-act="pause">${R.paused ? 'Run the clock' : 'Pause the clock'}</button><button type="button" class="btn sm" data-act="panel" data-x="why" aria-expanded="${R.panel === 'why'}">Notes on this view</button>`;
  const b = $('#review'); if (b.dataset.h !== html) { const f = b.contains(document.activeElement) ? pathOf(document.activeElement) : null; b.innerHTML = html; b.dataset.h = html; if (f) $(f, b)?.focus(); }
  b.classList.toggle('more', !!R.opts); const ix = $('#index'), wy = $('#why'); ix.hidden = R.panel !== 'index'; wy.hidden = R.panel !== 'why';
  if (R.panel === 'index') ix.innerHTML = `<div class="stack"><div class="stack" style="gap:var(--space-2)"><h2>Make something happen on the floor</h2><div class="row">${btn('Break a thread', 'make', { x: 'break', c: 'sm' })}${btn('Open a gate', 'make', { x: 'wait', c: 'sm' })}${btn('Merge a job', 'make', { x: 'merge', c: 'sm' })}${btn(S.held ? 'Start the line' : 'Stop the line', 'make', { x: 'pull', c: 'sm' })}${btn('Search', 'search', { c: 'sm' })}${btn('First day, with no jobs', 'first', { c: 'sm' })}${btn('Wrong token', 'badtoken', { c: 'sm' })}</div></div><h2>All views</h2><div class="g3">${VIEWLIST.map(g => `<section><h3>${g[0]}</h3>${g[1].map(v => `<a href="#${v[0]}" ${v[0] === h ? 'aria-current="page"' : ''}>${v[1]}</a>`).join('')}</section>`).join('')}</div><p class="small quiet">The people, jobs and figures are samples. The clock runs 12 times too fast.</p></div>`;
  if (R.panel === 'why') wy.innerHTML = `<div class="secthead"><h2>Notes on this view</h2><button type="button" class="iconbtn" data-act="panel" data-x="why" aria-label="Close">${icon('x')}</button></div><ul>${(NOTES[r.note] || NOTES.jobs).map(n => `<li>${esc(n)}</li>`).join('')}</ul><a class="small" href="#reasons">Why it looks like this</a>`;
}

/* Painting and the clock */
function paint() {
  const now = performance.now();
  for (const c of $$('canvas[data-draw]', app)) {
    const b = c.getBoundingClientRect(); if (!b.width || b.bottom < 0 || b.top > innerHeight) continue;
    const k = c.dataset.draw;
    if (k === 'loom') drawLoom(c);
    else if (k === 'band') { const j = jobById(c.dataset.j); if (j) drawBand(c, j); }
    else if (k === 'site') drawBand(c, SITE.job);
    else if (k === 'demo') { const d = DEMOS[c.dataset.i], [x, r] = fit(c), t = PLAY[c.dataset.i]; let p = 1; if (d.loop) p = calm.matches ? 0 : (now % d.ms) / d.ms; else if (t !== undefined && now >= t && !calm.matches) p = Math.max(0, Math.min(1, (now - t - 350) / d.ms)); x.save(); d.d(x, r.width, p); x.restore(); }
    else if (k === 'signin') enter(c, now);
  }
}
function enter(c, now) {
  const [x, r] = fit(c), rows = Math.max(3, Math.floor(r.height / 76)), gap = r.height / rows, mid = Math.floor(rows / 2), live = calm.matches ? 0 : now / 45;
  for (let i = 1; i < r.width / 56; i++) { x.fillStyle = INK.warp; x.fillRect(i * 56, 0, 1, r.height); }
  for (let i = 0; i < rows; i++) {
    const y = gap * (i + 0.5), e = r.width * (0.42 + ((i * 7) % 5) * 0.11), bad = i === mid && UI.badtoken;
    if (bad) { const p = calm.matches ? 1 : Math.min(1, (now - UI.badtoken) / 320); yarn(x, line(0, y, e - 28, y), INK.thread, 6, 0); snap(x, e, y, p); continue; }
    x.setLineDash([1.5, 6]); x.strokeStyle = INK['bed-ink-2']; x.lineWidth = 1.5; x.beginPath(); x.moveTo(e + 34, y); x.lineTo(r.width, y); x.stroke(); x.setLineDash([]);
    yarn(x, line(0, y, e, y), INK.thread, 6, live); for (let q = 56 + (i % 3) * 56; q < e - 30; q += 168) peg(x, q, y, 22); shuttle(x, e, y, 1.4);
  }
}
S.listeners.push(why => {
  if (why === 'line') { if (here() === 'job-2f6d') { const t = $('#trans'); if (t) { const l = S.stream[S.stream.length - 1]; t.insertAdjacentHTML('beforeend', tline(l).replace('<li>', '<li class="in">')); return; } } return; }
  if (R.view === 'full' || R.view === 'error') render(); else drawRail(route());
});
const PAT = [[1, 1], [1, 1], [0, 1], [1, 1], [1, 1], [1, 0], [1, 1], [0, 1]];
function evalTick() { for (const e of EVALS) if (e.ended < e.jobs && S.t - (e.t || 0) > 2) { if (e.t !== undefined) { const p = PAT[e.ended % 8]; e.ended++; e.n++; e.live[0] += p[0]; e.cand[0] += p[1]; if (e.ended % 3) { e.live[1] += p[0]; e.cand[1] += p[1]; } if (/^eval/.test(here())) render(); } e.t = S.t; } }
let before = performance.now(), drew = 0, told = 0;
function frame(now) {
  const ms = Math.min(200, now - before); before = now;
  if (!R.paused && !over.firstChild && R.view === 'full') { advance(ms / 60000 * S.speed); evalTick(); }
  if (now - told > 250) { told = now; live(); if (here().startsWith('job-') && here() !== 'job-2f6d' && R.view === 'full') render(); }
  if (now - drew > (calm.matches ? 500 : 30)) { drew = now; paint(); }
  requestAnimationFrame(frame);
}
new MutationObserver(() => { readInk(); bar(route()); }).observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => { readInk(); bar(route()); });
const wide = new ResizeObserver(() => { cordUp(); if (here() === 'insights') plot(); }); wide.observe(app);
let mode = ''; new ResizeObserver(() => { const m = navMode() + roomy(); if (m !== mode) { mode = m; drawRail(route()); } }).observe(frm);

window.claude?.hot?.snapshot(() => ({ draft: UI.draft, role: R.role, phone: R.phone, cast: val('cast-p') }));
function start(d) {
  if (d && d.draft) { UI.draft = d.draft; R.role = d.role || 'Admin'; R.phone = !!d.phone; $('#stage').classList.toggle('phone', R.phone); }
  readInk(); render(true); if (d && d.cast && $('#cast-p')) $('#cast-p').value = d.cast; requestAnimationFrame(frame);
}
if (window.claude?.hot?.ready) window.claude.hot.ready(start); else start(window.claude?.hot?.data ?? {});
}
