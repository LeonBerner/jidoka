/* Small parts that every view uses. */
const esc = s => String(s).replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const PATHS = {
  search: '<circle cx="11" cy="11" r="7"/><path d="m20 20-4-4"/>', plus: '<path d="M12 5v14M5 12h14"/>', x: '<path d="m6 6 12 12M18 6 6 18"/>', check: '<path d="m5 12 5 5L20 7"/>',
  floor: '<path d="M3 6h7M3 12h10M3 18h5"/><path d="M17 3v18"/>', jobs: '<path d="M8 6h13M8 12h13M8 18h13M3 6h.01M3 12h.01M3 18h.01"/>', pipelines: '<path d="M2 12h20M6 8v8M12 8v8M18 8v8"/>',
  runners: '<rect x="3" y="4" width="18" height="7" rx="1"/><rect x="3" y="13" width="18" height="7" rx="1"/><path d="M7 7.5h.01M7 16.5h.01"/>', insights: '<path d="M5 20v-6M12 20V9M19 20V4"/>', panel: '<rect x="3" y="4" width="18" height="16" rx="1"/><path d="M9 4v16"/>',
  chev: '<path d="m9 6 6 6-6 6"/>', undo: '<path d="M9 14 4 9l5-5"/><path d="M4 9h10a6 6 0 0 1 0 12h-3"/>', play: '<path d="M7 4v16l13-8Z"/>', copy: '<rect x="9" y="9" width="11" height="11" rx="1"/><path d="M5 15H4V4h11v1"/>',
  ext: '<path d="M14 4h6v6M20 4l-9 9M18 14v6H4V6h6"/>', back: '<path d="M19 12H5M11 6l-6 6 6 6"/>',
};
const icon = (n, cls) => `<svg class="icon ${cls || ''}" viewBox="0 0 24 24" aria-hidden="true">${PATHS[n]}</svg>`;
/* The state glyph is the thread itself: taut, slack, broken, on the spool, or cut. */
const GLYPH = {
  run: '<path d="M2 7h11"/><path class="f" d="M11 7c4-6 9-4 15 0-6 4-11 6-15 0Z"/>',
  wait: '<path class="o" d="M3 3c5 11 17 11 22 0"/><path class="c" d="M3 3c5 11 17 11 22 0"/>',
  stop: '<path d="M2 7h7M10 7l3-4M10 7l3 0M10 7l3 4M19 9l7 3M19 9l-2-3"/>',
  done: '<path d="M2 7h24"/><circle class="f" cx="14" cy="7" r="5"/>',
  queue: '<path d="M9 1.5v11M19 1.5v11M9 7h10" /><path d="M14 3v8" stroke-width="7" stroke-linecap="butt"/>',
  cut: '<path d="M2 7h8M18 7h8M15.500 1.500l-3 11"/>',
  none: '<path d="M2 7h24" stroke-dasharray="1 5"/>',
};
const glyph = s => `<svg class="g ${s}" viewBox="0 0 28 14" width="28" height="14" aria-hidden="true">${GLYPH[s]}</svg>`;
const STATE = { running: ['run', 'Running'], ci: ['run', 'Waits for checks'], gate: ['wait', 'Waits at a gate'], held: ['wait', 'Waits for a merge'], push: ['wait', 'Push held'], failed: ['stop', 'Stopped'], queued: ['queue', 'Queued'], merged: ['done', 'Merged'], cut: ['cut', 'Cancelled'] };
const state = (s, w) => `<span class="state" data-s="${s}">${glyph(s)}${esc(w)}</span>`;
const jstate = j => state(STATE[j.state][0], STATE[j.state][1]);
const btn = (txt, act, o = {}) => `<button type="button" class="btn ${o.c || ''}" data-act="${act}" ${o.x !== undefined ? `data-x="${esc(o.x)}"` : ''} ${o.id ? `id="${o.id}"` : ''} ${o.off ? 'disabled' : ''}>${o.i ? icon(o.i) : ''}${esc(txt)}</button>`;
const link = (txt, to, c, i) => `<a class="btn ${c || ''}" href="#${to}">${i ? icon(i) : ''}${esc(txt)}</a>`;
const holdBtn = (txt, act, x) => `<button type="button" class="btn main hold act" data-hold="${act}" data-x="${esc(x)}" aria-describedby="holdhint"><span class="fill"></span><span class="lbl">${icon('check')}<span>${esc(txt)}</span></span></button>`;
const ext = (txt) => `<a href="#" data-act="outside">${esc(txt)}<span class="sr"> (opens another site)</span></a>`;
const select = (id, label, opts, val, hide) => `<div class="field"><label for="${id}" ${hide ? 'class="sr"' : ''}>${esc(label)}</label><select class="input" id="${id}">${opts.map(o => `<option ${o === val ? 'selected' : ''}>${esc(o)}</option>`).join('')}</select></div>`;
const money = n => '$' + n.toFixed(2);
const facts = rows => `<dl class="facts">${rows.filter(Boolean).map(r => `<div><dt>${esc(r[0])}</dt><dd>${r[1]}</dd></div>`).join('')}</dl>`;
const head = (h, sub, acts) => `<div class="head"><div><h1 tabindex="-1">${h}</h1>${sub ? `<p class="quiet">${sub}</p>` : ''}</div>${acts ? `<div class="acts">${acts}</div>` : ''}</div>`;

/* A job as a line of 148 pixels, for a row of a table */
function mini(j) {
  const steps = j.steps || PIPES[j.pipe].steps.map(() => ({ s: 0 })), n = steps.length, w = 144 / n, k = j.state === 'merged' ? n : j.steps ? cur(j) : n;
  const waits = ['gate', 'held', 'push'].includes(j.state), broke = ['failed', 'cut'].includes(j.state);
  const e = 2 + (k < 0 ? 0 : Math.min(144, w * (k + (waits ? 0 : 0.5)))), pegs = steps.map((s, i) => `<path d="M${(2 + i * w).toFixed(1)} ${i <= k ? '4v10' : '6v6'}" stroke-width="2" ${i > k ? 'opacity=".45"' : ''}/>`).join('');
  let d = `<path d="M2 9H${e.toFixed(1)}" stroke-width="3"/>`;
  if (k < n) d += `<path d="M${(waits ? e + w : e + 6).toFixed(1)} 9H146" stroke-width="1.5" stroke-dasharray="1 4" opacity=".6"/>`;
  if (waits) { const s = `M${e.toFixed(1)} 9q${(w / 2).toFixed(1)} 13 ${w.toFixed(1)} 0`; d += `<g class="g wait"><path class="o" d="${s}"/><path class="c" d="${s}"/></g>`; }
  if (j.state === 'failed') d += `<g class="g stop"><path d="M${(e - 1).toFixed(1)} 9l5-4m-5 4h5m-5 0l5 4"/></g>`;
  return `<svg class="mini" viewBox="0 0 148 18" fill="none" stroke="currentColor" stroke-linecap="round" aria-hidden="true">${pegs}${d}</svg>`;
}
/* A diff. A line number opens a comment under its line. */
const diff = (key, rows) => `<div class="diff">${rows.map(r => `<div class="${r[1] === '+' ? 'add' : r[1] === '-' ? 'del' : ''}"><button type="button" data-act="comment" data-x="${key}:${r[0]}" aria-label="Comment on line ${r[0]}">${r[0]}</button><span>${r[1] === '-' ? '−' : r[1]}</span><span>${esc(r[2])}</span></div>`).join('')}</div>`;
const file = (key, name, add, del, rows, open) => `<details class="file" data-file="${key}" ${open ? 'open' : ''}><summary>${icon('chev', 'chev')}<code>${esc(name).replace(/\//g, '/<wbr>')}</code><span class="end num">+${add} −${del}</span></summary><div class="in">${diff(key, rows)}<div class="cm" data-for="${key}"></div></div></details>`;

const CHANGES = {
  '4e1c': [
    ['g1', 'migrations/0042_customer_region.sql', 2, 0, [[1, '+', 'ALTER TABLE customers ADD COLUMN region text;'], [2, '+', 'CREATE INDEX CONCURRENTLY customers_region_idx ON customers (region);']]],
    ['g2', 'internal/customers/region.go', 4, 1, [[18, ' ', 'func regionFor(country string) string {'], [19, '-', '\treturn regions[country]'], [19, '+', '\tif region, ok := regions[country]; ok {'], [20, '+', '\t\treturn region'], [21, '+', '\t}'], [22, '+', '\treturn "other"'], [23, ' ', '}']]],
    ['g3', 'scripts/backfill.sh', 1, 1, [[3, ' ', 'set -euo pipefail'], [4, '-', 'batch=1000'], [4, '+', 'batch=5000']]]],
  '91bd': [
    ['h1', 'web/src/deliveries/table.tsx', 2, 1, [[41, ' ', '<TableCell>{delivery.status}</TableCell>'], [42, '-', '<TableCell>{delivery.lastAttempt}</TableCell>'], [42, '+', '<TableCell>{delivery.attempts} of {delivery.maxAttempts}</TableCell>'], [43, '+', '<TableCell>{relative(delivery.lastAttempt)}</TableCell>']]],
    ['h2', 'web/src/deliveries/table.test.tsx', 1, 1, [[17, '-', "expect(row).toHaveTextContent('2 minutes ago')"], [17, '+', 'expect(row).toHaveTextContent(/ago/)']]]],
  d510: [['p1', '.github/workflows/release.yml', 3, 1, [[58, ' ', '      - name: Upload the archives'], [59, '-', '        run: ./scripts/upload.sh dist'], [59, '+', '        run: |'], [60, '+', '          cosign sign-blob --yes dist/checksums.txt > dist/checksums.sig'], [61, '+', '          ./scripts/upload.sh dist']]]],
  c07a: [['c1', 'internal/invoices/total.go', 2, 1, [[31, ' ', 'for _, line := range inv.Lines {'], [32, '-', '\tsum += line.Amount * line.Quantity'], [32, '+', '\tsum += math.RoundToEven(line.Amount * line.Quantity)'], [33, ' ', '}'], [34, '+', 'return int64(sum)']]]],
  '2f6d': [['i1', 'internal/invoices/handler.go', 3, 1, [[22, '-', 'rows, total, err := s.store.Invoices(ctx, page)'], [22, '+', 'rows, next, err := s.store.InvoicesAfter(ctx, cursor, limit)'], [23, ' ', 'if err != nil {'], [24, ' ', '\treturn err'], [25, ' ', '}'], [26, '+', 'if next != "" {'], [27, '+', '\tres.NextCursor = next']]]],
  b38e: [['b1', 'internal/auth/reset.go', 3, 0, [[14, '+', 'if !s.limit.Allow("reset:" + email) {'], [15, '+', '\treturn problem.TooManyRequests(time.Hour)'], [16, '+', '}'], [17, ' ', 'token, err := s.tokens.Create(ctx, email)']]]],
  f201: [['f1', 'migrations/0043_invoice_search.sql', 1, 0, [[1, '+', 'CREATE INDEX CONCURRENTLY invoices_search_idx ON invoices USING gin (search);']]]],
  '5c19': [['d1', 'web/src/lib/date.ts', 1, 1, [[1, '-', "import moment from 'moment'"], [1, '+', "import { format } from 'date-fns'"]]]],
  e774: [['o1', 'internal/webhooks/handler.go', 3, 0, [[38, ' ', 'hook, err := s.store.Webhook(ctx, id)'], [39, '+', 'if errors.Is(err, store.ErrNotFound) {'], [40, '+', '\treturn problem.NotFound("webhook")'], [41, '+', '}'], [42, ' ', 'if err != nil {']]]],
};
const nfiles = id => (CHANGES[id] || []).length;
const changes = (id, open) => CHANGES[id] ? CHANGES[id].map(f => file(f[0], f[1], f[2], f[3], f[4], open)).join('') : '<p class="note">This sample job has no diff. Open one of the jobs in “All views” to read one.</p>';
/* What the agent said in a job that has no live transcript */
const told = j => { const f = (CHANGES[j.id] || []).map(c => c[1]); return [['said', 'I read the code that this touches, and its tests, before I change it.'], ...f.map(n => ['Read', n]), ['said', 'The change fits in the pattern that is there, so I add nothing new.'], ...f.map(n => ['Edit', n]), ['Run', j.repo.endsWith('web') ? 'npm test' : 'go test ./...'], ['said', j.over ? '11 of 34 files use the new library now. I go on with the next one.' : 'The tests of this package pass.']]; };
