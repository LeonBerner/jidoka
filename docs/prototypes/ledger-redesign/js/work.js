/* Floor, Jobs, one job, New job, Sign in */
const waiting = () => JOBS.concat(MORE).filter(j => ['gate', 'held', 'push'].includes(j.state));
const mine = () => JOBS.filter(j => ['gate', 'held', 'push'].includes(j.state));
const stopped = () => JOBS.filter(j => j.state === 'failed');
const order = j => ({ failed: 0, gate: 1, push: 1, held: 1, running: 2, ci: 3, queued: 4 }[j.state]);
const count = (n, one, many) => n + ' ' + (n === 1 ? one : many);

function why(j) {
  const k = cur(j), s = j.steps[k];
  switch (j.state) {
    case 'gate': return `<span class="say wait">Approve or deny</span><span class="q" data-live="wait:${j.id}"></span>`;
    case 'held': return `<span class="say wait">Merge or close</span><span class="q" data-live="wait:${j.id}"></span>`;
    case 'push': return `<span class="say wait">Allow the push</span><span class="q" data-live="wait:${j.id}"></span>`;
    case 'failed': return `<span class="say stop">Stopped at ${esc(s.n)}</span><span class="q">Nothing was pushed</span>`;
    case 'running': return `<b>${esc(s.n)}, <span class="num" data-live="step:${j.id}"></span></b><span class="q">${j.parked ? 'Holds at the next step' : `usually ${s.use[1] < 1 ? 'under 1m' : Math.max(1, s.use[0]) + ' to ' + s.use[1] + 'm'}`}</span>`;
    case 'ci': return `<b>Waits for checks</b><span class="q">#${j.pr}, low risk</span>`;
    case 'queued': return `<b>Queued</b><span class="q">${j.needs ? 'No runner online has Codex' : S.held ? 'The line is stopped' : 'A runner takes it next'}</span>`;
  }
  return '';
}
function lane(j) {
  const html = `<a class="lane ${j.fresh ? 'in' : ''}" data-j="${j.id}" href="#job-${j.id}"><span><span class="t">${esc(j.title)}</span><span class="m">${esc(j.repo)}, ${esc(j.pipe)}</span></span><span class="slot"></span><span class="r">${why(j)}</span></a>`;
  j.fresh = false; return html;
}
function clothRow(d) {
  const n = d.took ? Math.min(12, Math.max(3, Math.round(d.took / 3))) : 4;
  const w = `<svg class="weft" width="96" height="48" viewBox="0 0 96 48" preserveAspectRatio="xMinYMid slice" fill="none" stroke="currentColor" stroke-width="3" aria-hidden="true">${Array.from({ length: 6 }, (_, i) => `<path d="M${8 + i * 16} 0v48" stroke-width="1.5" opacity=".35"/>`).join('')}${[14, 24, 34].map((y, r) => Array.from({ length: 6 }, (_, i) => (i + r) % 2 ? `<path d="M${i * 16 + 1.500} ${y}h13"/>` : '').join('') + `<path d="M0 ${y}h96" stroke-width="1.25" opacity=".55"/>`).join('')}</svg>`;
  const html = `<a class="${d.fresh ? 'in' : ''}" href="#job-${d.id}">${w}<span><strong>${esc(d.title)}</strong><br><span class="quiet tiny">${esc(d.repo)} #${d.pr}</span></span><span class="quiet nowrap">${d.who === 'Jidoka' ? 'Merged by Jidoka, low risk' : 'Merged by ' + esc(d.who)}</span><span class="num nowrap quiet">${clock(d.at)}</span></a>`;
  d.fresh = false; return html;
}
function floorTitle() {
  const w = mine().length, f = stopped().length, r = JOBS.filter(j => ['running', 'ci'].includes(j.state)).length;
  if (S.held) return 'The line is stopped';
  if (!w && !f) return r ? 'Nothing waits for you' : 'The line is clear';
  const a = f ? count(f, 'job stopped', 'jobs stopped') : '', b = w ? count(w, 'waits for you', 'wait for you') : '';
  return a && b ? a + ', ' + b : a || (w === 1 ? '1 job waits for you' : w + ' jobs wait for you');
}
const REPOS = ['harbor/api', 'harbor/web', 'harbor/docs'];
const VIEWS = {};
VIEWS.floor = {
  title: 'Floor', nav: 'floor',
  render() {
    const r = JOBS.filter(j => ['running', 'ci'].includes(j.state)).length, q = JOBS.filter(j => j.state === 'queued').length;
    const sub = `${count(r, 'job is', 'jobs are')} on the line and ${q} ${q === 1 ? 'is' : 'are'} queued. ${DONE.length} merged today.`;
    return `<div class="wrap floorhead">${head(floorTitle(), sub)}</div>
    <section class="bed loom" aria-label="Every live job. Time runs from left to right."><canvas aria-hidden="true" data-draw="loom"></canvas>
      <div class="loomhead"><span>Job</span><span></span><span style="text-align:right">What it needs</span></div>
      ${JOBS.slice().sort((a, b) => order(a) - order(b)).map(lane).join('')}
      <form class="cast act" data-form="cast"><div class="field"><label for="cast-p">New job</label><input class="input" id="cast-p" placeholder="Return 404 for an unknown invoice ID" autocomplete="off"></div>${select('cast-r', 'Project', REPOS, 'harbor/api')}${select('cast-o', 'In this prototype, it', ['passes its checks', 'stops at a check', 'gets a medium rating'], 'passes its checks')}<button class="btn" type="submit">Start job</button></form>
    </section>
    <div class="wrap"><div class="cols"><section class="sect"><div class="secthead"><h2>Merged today</h2><a class="small" href="#jobs-merged">All merged jobs</a></div><div class="cloth sheet">${DONE.slice(0, 6).map(clothRow).join('')}</div></section>
      <div class="stack lg"><section class="sect"><h2>Runners</h2>${facts([['build-02', '<span data-live="slots"></span> of 4 slots busy'], ['mac-studio', '1 of 2 slots busy'], ['ci-runner-old', state('stop', 'No contact for 1d 20h')]])}</section>
      <section class="sect"><h2>Starts next</h2>${facts([['18:15 today', '<a href="#automations">stale-branches</a>'], ['02:30', '<a href="#automations">nightly-e2e</a>'], ['09:00', '<a href="#automations">docs-sync</a>']])}</section></div></div></div>`;
  },
  empty: () => `<div class="wrap floorhead">${head('Set up the line', 'Jidoka needs a code host, a runner and a project. Then it can run a job.')}</div>
    <section class="bed"><div class="wrap" style="padding-block:var(--space-8)"><ol class="stack">${[['done', 'Connect GitHub', 'Connected as harbor-jidoka', ''], ['none', 'Connect a runner', 'A runner is a daemon on a laptop, a VM or a cluster. It dials out, so it needs no open port.', link('Connect a runner', 'runners', 'main act')], ['none', 'Add a project', 'A project is a repository that Jidoka can work on.', ''], ['none', 'Start a job', 'It pushes nothing when a check fails, and a person merges until you turn on auto-merge.', '']].map(s => `<li class="row" style="flex-wrap:nowrap;align-items:start">${glyph(s[0])}<span style="flex:1"><strong>${s[1]}</strong><br><span class="small">${s[2]}</span></span>${s[3]}</li>`).join('')}</ol></div></section>`,
};

/* Jobs */
const UI = { jq: '', jv: 'all', jr: 'All projects', sel: -1, step: {}, tab: {}, seen: {}, draft: {}, days: 30, table: false, inspect: 1, reveal: '', invites: [['sofiak', 'Member, made yesterday, ends 7 June'], ['finance@harbor.example', 'Viewer, made 27 May, ends tomorrow']] };
const allJobs = () => JOBS.concat(MORE, DONE);
const JV = { all: ['All', () => true], wait: ['Waits for a person', j => STATE[j.state][0] === 'wait'], line: ['On the line', j => ['running', 'ci', 'queued'].includes(j.state)], stop: ['Stopped', j => j.state === 'failed'], merged: ['Merged', j => j.state === 'merged'], mine: ['Started by me', j => j.by === 'mlindqvist'] };
const updated = j => j.state === 'merged' ? j.at : j.failAt || (j.steps && cur(j) >= 0 ? (['running', 'ci'].includes(j.state) ? S.t : j.steps[cur(j)].s) : j.queuedAt || S.t);
function jobRows() {
  const q = UI.jq.toLowerCase();
  return allJobs().filter(JV[UI.jv][1]).filter(j => UI.jr === 'All projects' || j.repo === UI.jr).filter(j => !q || (j.title + ' ' + j.id + ' ' + j.repo + ' ' + (j.pr || '')).toLowerCase().includes(q)).sort((a, b) => updated(b) - updated(a));
}
const jobRow = (j, i) => `<tr class="go ${i === UI.sel ? 'sel' : ''}" data-go="job-${j.id}"><td><a class="name" href="#job-${j.id}"><strong>${esc(j.title)}</strong></a><span class="sub"><code>j_${j.id}</code> in ${esc(j.repo)}</span></td><td>${jstate(j)}</td><td>${mini(j)}</td><td class="${j.pr ? '' : 'none'}">${j.pr ? `#${j.pr}` : '<span class="quiet">None</span>'}</td><td>${esc(j.by)}</td><td class="n">${money(j.cost)}</td><td class="n quiet">${span(S.t - updated(j))} ago</td></tr>`;
VIEWS.jobs = {
  title: 'Jobs', nav: 'jobs',
  render() {
    const rows = jobRows();
    return `<div class="wrap">${head('Jobs', 'Every job, newest change first.')}
      <div class="stack"><div class="tabs" role="group" aria-label="Views">${Object.entries(JV).map(([k, v]) => `<button type="button" aria-pressed="${UI.jv === k}" data-act="jv" data-x="${k}">${v[0]} <span class="num quiet">${allJobs().filter(v[1]).length}</span></button>`).join('')}</div>
      <div class="filters"><div class="grow field"><label class="sr" for="jq">Search jobs</label><input class="input" style="width:100%" id="jq" type="search" placeholder="Title, ID or pull request" value="${esc(UI.jq)}"></div>${select('jr', 'Project', ['All projects'].concat(REPOS), UI.jr, 1)}<span class="tiny quiet nowrap keys"><kbd>J</kbd> <kbd>K</kbd> move, <kbd>Enter</kbd> opens</span></div>
      <div class="sheet tbl">${rows.length ? `<table class="rt jobs"><thead><tr><th>Job</th><th>State</th><th>Steps</th><th>Pull request</th><th>Started by</th><th class="n">Spend</th><th class="n">Changed</th></tr></thead><tbody>${rows.map(jobRow).join('')}</tbody></table>` : `<div class="bare"><h2>No job matches</h2><p class="quiet">Remove the search or the filter to see all ${allJobs().length} jobs.</p>${btn('Clear search and filters', 'clearjobs')}</div>`}</div></div></div>`;
  },
  empty: () => `<div class="wrap">${head('Jobs')}<div class="sheet bare">${glyph('none')}<h2>No jobs yet</h2><p class="quiet">Start one here, from an issue, on a schedule or through the API. Each job gets its own branch and its own pull request.</p>${link('Start the first job', 'new', 'main act')}</div></div>`,
};

/* One job */
const GATE = {
  '4e1c': { q: 'Apply this backfill to production?', body: 'It writes a region to each of the 1,204,331 customer rows, in batches of 5,000.', three: [['Runs for', 'About 9 minutes'], ['Locks', 'One batch at a time, 40 ms at most'], ['To undo it', 'Drop the column. No old value is lost.']], kind: 'gate', odd: '3 countries have no region (AQ, BV, HM). Their rows get “other”.', yes: 'Approve the backfill', back: 'implement', limit: '23h 22m' },
  '8aa0': { q: 'Start these 4 jobs?', body: 'The plan splits the work into one job for each service. Each job opens its own pull request.', three: [['Repositories', '3'], ['Budget together', '$32.00'], ['Order', 'The library first, then the three services']], kind: '', yes: 'Approve the 4 jobs', back: 'plan', limit: '22h 28m' },
};
const LINKED = [['Add the audit client to the shared library', 'harbor/api', 'queued', 'Starts when you approve'], ['Write audit events from the billing service', 'harbor/api', 'queued', 'After the library merges', 1], ['Write audit events from the web app', 'harbor/web', 'queued', 'After the library merges', 1], ['Document the audit log', 'harbor/docs', 'queued', 'After both services merge', 1]];
function steps(j) { if (!j.steps) j.steps = PIPES[j.pipe].steps.map(s => ({ n: s[0], kind: s[1], who: s[2], use: s[3], dur: s[4], s: j.at - j.took, e: j.at })); return j.steps; }
function dtext(j, s, i) {
  const k = j.state === 'merged' ? 99 : cur(j);
  if (i > k) return 'Not reached';
  if (i === k && j.state === 'running') return `<b data-live="step:${j.id}"></b>, usually ${s.use[1] < 1 ? 'under 1m' : s.use[0] + ' to ' + s.use[1] + 'm'}`;
  if (i === k && ['gate', 'held', 'push'].includes(j.state)) return `<b>Waits <span data-live="wait:${j.id}"></span></b>`;
  if (i === k && j.state === 'failed') return '<b>Stopped here</b>';
  if (i === k && j.state === 'cut') return 'Cancelled here';
  return s.kind === 'gate' ? 'Approved' : spanS(j.state === 'merged' && !j.start ? s.dur : (s.e || s.s) - s.s) + (s.kind === 'agent' ? ', ' + s.who : '');
}
function ask(j) {
  const seen = (UI.seen[j.id] || new Set()).size;
  const foot = (total, hint, main, rest) => `<footer class="act"><p class="small quiet" id="holdhint">${total ? `<span data-seen="${total}">You opened ${seen} of ${total} files.</span> ` : ''}${hint}${UI.early === j.id ? ' <strong>Keep it down until the bar is full.</strong>' : ''}</p><div class="row"><div class="reason"><label class="sr" for="why-${j.id}">Reason</label><input class="input" id="why-${j.id}" placeholder="${j.state === 'gate' ? 'Reason, if you say no' : 'Reason, kept with the job'}"></div>${main}${rest}</div></footer><p class="viewonly note" style="margin:0 var(--space-6) var(--space-6)">You are a viewer. A member or an admin can answer this.</p>`;
  if (j.state === 'gate') {
    const g = GATE[j.id] || { q: 'Continue with this change?', body: 'The pipeline asks a person before it goes on.', three: [['Runs for', 'About 8 minutes'], ['To undo it', 'Drop the column'], ['Budget left', money(j.budget - j.cost)]], kind: 'other', yes: 'Approve', back: 'implement', limit: '24h' };
    return `<section class="sheet ask" aria-labelledby="askh"><header><span>Gate <code>${j.steps[cur(j)].n}</code></span><span>Denies itself in ${g.limit}</span></header><div><div class="stack" style="gap:var(--space-2)"><h2 id="askh">${g.q}</h2><p>${g.body}</p></div>
      <dl class="three">${g.three.map(t => `<div><dt>${t[0]}</dt><dd>${t[1]}</dd></div>`).join('')}</dl>${g.odd ? `<p class="note wait">${g.odd}</p>` : ''}
      ${g.kind ? `<div class="stack"><h3>The change</h3><div>${changes(j.id)}</div></div>` : linked()}</div>${foot(g.kind ? nfiles(j.id) : 0, 'Hold to approve. Send back runs the job again from ' + g.back + '.', holdBtn(g.yes, 'approve', j.id), btn('Send back', 'sendback', { x: j.id, i: 'undo' }) + btn('Deny', 'deny', { x: j.id, c: 'danger' }))}</section>`;
  }
  if (j.state === 'held') return `<section class="sheet ask" aria-labelledby="askh"><header><span>Pull request #${j.pr}</span><span>Its checks passed</span></header><div><div class="stack" style="gap:var(--space-2)"><h2 id="askh">Merge this change?</h2><p>${j.fork ? 'A person merges a forked job. Compare the two below, and keep one.' : AM[j.repo.split('/')[1]] ? 'Jidoka leaves this one to a person.' : j.repo + ' is in observe mode, so Jidoka merges nothing there. A person does.'}</p></div>
      ${j.fork ? forked() : ''}<div class="stack"><h3>The change</h3><div>${changes(j.id)}</div></div>
      <details class="file"><summary>${icon('chev', 'chev')}<span>What the merge gate said</span><span class="end">Read the change first</span></summary><div class="in stack"><p><strong>${j.risk === 'low' ? 'Low' : 'Medium'} risk.</strong> ${j.risk === 'low' ? 'One query changes, and its test covers the old and the new order.' : j.id === '91bd' ? 'The change makes a test accept any time that ends in “ago”. The old test named the time.' : 'Clients can see this change, and one of them may depend on the old answer.'}</p><p class="quiet small">The merge gate is an agent. Its rating is judgment, and it does not prove that the change is correct.</p></div></details></div>${foot(nfiles(j.id), 'Hold to merge.', holdBtn('Merge #' + j.pr, 'mergepr', j.id), btn('Ask for a change', 'reply', { x: j.id, i: 'undo' }) + btn('Close it', 'deny', { x: j.id, c: 'danger' }))}</section>`;
  if (j.state === 'push') return `<section class="sheet ask" aria-labelledby="askh"><header><span>Push held by the push guard</span><span>Nothing has left the workspace</span></header><div><div class="stack" style="gap:var(--space-2)"><h2 id="askh">Allow a push that changes a workflow?</h2><p><code>.github/workflows/release.yml</code> is a protected path. A workflow can use the secrets of the repository.</p></div>
      <dl class="three"><div><dt>Protected paths</dt><dd>1 file</dd></div><div><dt>Secrets found</dt><dd>None</dd></div><div><dt>Size</dt><dd>7 lines, under the limit</dd></div></dl><div class="stack"><h3>The change</h3><div>${changes(j.id, true)}</div></div></div>${foot(1, 'Hold to allow this one push. The rule stays.', holdBtn('Allow this push', 'approve', j.id), btn('Send back', 'sendback', { x: j.id, i: 'undo' }) + btn('Deny', 'deny', { x: j.id, c: 'danger' }))}</section>`;
  if (j.state === 'failed' && j.over) return `<section class="sheet ask stopped" aria-labelledby="askh"><header><span>Over budget</span><span>Stopped in <code>implement</code></span></header><div><div class="stack" style="gap:var(--space-2)"><h2 id="askh">This job spent its $8.00</h2><p>Jidoka stopped it and pushed nothing. It does not try again by itself.</p></div><div class="meter spent" role="img" aria-label="$8.11 of $8.00"><i></i></div><p class="small">$8.11 of $8.00. 11 of 34 files are done, and the work is saved at a checkpoint.</p></div><footer class="act"><div class="row"><div class="field" style="flex:0 1 160px"><label for="bud">New budget</label><input class="input num" id="bud" value="$16.00"></div><span style="flex:1"></span>${btn('Run again from implement', 'rerun', { x: j.id + ':1', c: 'main', i: 'play' })}</div></footer></section>`;
  if (j.state === 'failed') return `<section class="sheet ask stopped" aria-labelledby="askh"><header><span>Stopped at <code>${j.steps[cur(j)].n}</code></span><span>${clock(j.failAt)}</span></header><div><div class="stack" style="gap:var(--space-2)"><h2 id="askh">A check fails, and the agent’s fix failed too</h2><p>Jidoka pushed nothing. The work is saved, so you can run it again from here.</p></div>
      <pre class="log" tabindex="0">${j.id !== 'c07a' ? `$ go test ./...
<span class="bad">--- FAIL: TestKeepsOrder (0.02s)</span>
    order_test.go:31: got 2 rows, want 3
<span class="quiet">fix-checks changed one file and ran the test again</span>
<span class="bad">--- FAIL: TestKeepsOrder (0.02s)</span>
    order_test.go:31: got 2 rows, want 3` : `$ go test ./internal/invoices/...
<span class="bad">--- FAIL: TestTotalRoundsPerLine (0.00s)</span>
    total_test.go:58: total = 1043, want 1042
<span class="quiet">fix-checks changed total.go and ran the test again</span>
<span class="bad">--- FAIL: TestTotalRoundsPerLine (0.00s)</span>
    total_test.go:58: total = 1041, want 1042`}</pre>
      <div class="field act"><label for="why-${j.id}">Tell the agent what to do</label><textarea class="input" id="why-${j.id}" placeholder="${j.id === 'c07a' ? 'Round each line half to even, then add the lines.' : 'Say what the agent missed.'}"></textarea></div></div><footer class="act"><div class="row">${btn('Run again from implement', 'rerun', { x: j.id + ':1', c: 'main', i: 'play' })}${btn('Run only the check again', 'rerun', { x: j.id + ':2' })}</div></footer></section>`;
  if (j.state === 'queued') return `<section class="sheet ask calm" aria-labelledby="askh"><header><span>Queued</span><span>Fails by itself in 48m</span></header><div><h2 id="askh">Why it waits</h2><ul class="linked" style="margin-top:calc(var(--space-4) * -1)">${(j.needs ? [['wait', 'No runner online has Codex', 'The step <code>review</code> needs it. ci-runner-old has it, and has been silent for 1d 20h.', link('See runners', 'runners', 'sm')], ['done', 'harbor/web has a free place', '2 of 3 jobs run at once.', ''], ['done', 'The job is under its budget', '$0.00 of $8.00.', '']] : [['run', S.held ? 'The line is stopped' : 'A runner takes it next', S.held ? 'It starts when someone starts the line.' : 'build-02 has a free slot.', '']]).map(r => `<li class="cause">${glyph(r[0])}<span><strong>${r[1]}</strong><br><span class="quiet">${r[2]}</span></span>${r[3]}</li>`).join('')}</ul></div></section>`;
  if (j.state === 'merged') return `<section class="sheet ask calm" aria-labelledby="askh"><header><span>Merged by ${esc(j.who)}</span><span>${clock(j.at)}</span></header><div><div class="stack" style="gap:var(--space-2)"><h2 id="askh">Pull request #${j.pr} is on main</h2><p>${j.who === 'Jidoka' ? 'The merge gate rated it low risk, its checks passed, and auto-merge is on for this project.' : 'The merge gate rated it ' + j.risk + ' risk, and a person merged it.'}</p></div></div></section>`;
  return '';
}
const linked = () => `<div class="stack"><h3>Jobs that this one starts</h3><ul class="linked">${LINKED.map(l => `<li class="${l[4] ? 'sub' : ''}"><span><strong>${l[0]}</strong><br><span class="quiet tiny">${l[1]}</span></span>${state('queue', 'Not started')}<span class="quiet">${l[3]}</span></li>`).join('')}</ul></div>`;
const forked = () => `<table><thead><tr><th></th><th>This job</th><th>The first job, <code>j_f1c8</code></th></tr></thead><tbody>${[['Model', 'opus', 'sonnet'], ['Prompt', '“Add an index”', 'The same'], ['Lines changed', '14', '122'], ['Search, median', '38 ms', '51 ms'], ['Spend', '$2.60', '$1.12'], ['Pull request', '#2049', '#2047']].map(r => `<tr><td class="quiet">${r[0]}</td><td><strong>${r[1]}</strong></td><td>${r[2]}</td></tr>`).join('')}</tbody></table>`;

const TABS = ['Transcript', 'Log', 'Changes', 'Route'];
function panel(j) {
  const k = Math.max(0, UI.step[j.id] ?? (j.state === 'merged' ? 1 : j.state === 'running' ? cur(j) : 1)), s = j.steps[Math.min(k, j.steps.length - 1)], agent = s.kind === 'agent';
  let tab = UI.tab[j.id] || (agent ? 'Transcript' : 'Log'); if (!agent && ['Transcript', 'Route'].includes(tab)) tab = 'Log';
  const reached = j.state === 'merged' || s.s !== null;
  let body;
  if (!reached) body = `<p class="quiet">The job has not reached <code>${s.n}</code>. ${s.kind === 'gate' ? 'It waits there for a person.' : agent ? `It runs ${s.who} there.` : `It runs <code>${s.who}</code> there.`}</p>`;
  else if (tab === 'Transcript') body = `<ol class="trans" id="trans">${(j.id === '2f6d' && s.n === 'implement' ? S.stream : told(j).map((l, i) => [(s.s || 0) + i * 0.9, l[0], l[1]]).filter(l => s.e !== null || l[0] <= S.t || l[0] === s.s)).map(tline).join('')}</ol>`;
  else if (tab === 'Changes') body = `<div>${changes(j.id, true)}</div>`;
  else if (tab === 'Route') body = facts([['Playbook', 'New endpoint behaviour, because clients can see the change'], ['Principles', 'Follow the pattern that is there. Change the test with the code.'], ['Checks it ran', '<code>go test ./...</code>, <code>go vet ./...</code>'], ['Assumed', 'No client reads the total']]);
  else body = `<pre class="log" tabindex="0">${s.n === 'checkout' ? `Cloning ${esc(j.repo)} at 7c1e0b2\nBranch jidoka/j_${j.id}` : s.kind === 'gate' ? 'The job saved its workspace and gave its slot back.' : s.n === 'checkout' ? '' : `$ ${esc(s.who)}\n${s.e === null && j.state === 'running' ? (s.n === 'backfill' ? 'Batches of 5,000 rows run one at a time' : 'Runs now') : s.n === 'check' ? 'lint     passed   4s\nunit     passed  58s\ntypes    passed  22s' : s.n === 'dry-run' ? 'Snapshot of production from 06:00, read only\n1,204,331 rows would change\n0 rows would fail' : 'exit status 0'}`}</pre>`;
  return `<section class="sect"><div class="secthead"><h2><code>${s.n}</code></h2><span class="quiet small">${agent ? s.who + ' in ' + (s.who.includes('codex') ? 'Codex' : 'Claude Code') : s.kind === 'gate' ? 'A person answers' : 'A command'}</span></div><div class="sheet"><div class="tabs" style="padding-inline:var(--space-6)" role="group" aria-label="Views of the step">${TABS.filter(t => agent || !['Transcript', 'Route'].includes(t)).map(t => `<button type="button" aria-pressed="${t === tab}" data-act="tab" data-x="${j.id}:${t}">${t}</button>`).join('')}</div><div class="pad">${body}</div></div></section>`;
}
const tline = l => `<li><time>${clock(l[0])}</time>${l[1] === 'said' ? `<span class="said">${esc(l[2])}</span>` : `<span class="v">${l[1]}</span><code>${esc(l[2])}</code>`}</li>`;
function renderJob(id) {
  const j = jobById(id); if (!j) return `<div class="wrap">${head('No job has this ID', `j_${esc(id)} is not in this Jidoka.`, link('Open jobs', 'jobs'))}</div>`;
  steps(j); const k = UI.step[id] ?? (j.state === 'merged' ? 1 : j.state === 'running' || cur(j) < 0 ? cur(j) : 1), live = ['running', 'ci', 'gate', 'held', 'push', 'queued'].includes(j.state);
  const a = ask(j), p = j.state === 'queued' ? '' : panel(j);
  return `<div class="wrap" style="padding-bottom:var(--space-6)">${head(esc(j.title), '', '')}<div class="secthead"><div class="row">${jstate(j)}<span class="quiet small"><code>j_${j.id}</code> in ${esc(j.repo)}</span>${j.runs > 1 ? `<span class="tag">Run ${j.runs}, tied on where run ${j.runs - 1} ended</span>` : ''}</div><div class="acts act">${live ? btn('Cancel job', 'cancel', { x: id, c: 'sm' }) : ''}${j.state !== 'queued' ? btn('Fork', 'fork', { x: id, c: 'sm' }) : ''}${j.state === 'running' ? btn('Send a note', 'reply', { x: id, c: 'sm' }) : ''}</div></div></div>
  <section class="bed band" aria-label="The steps of this job"><div class="stations" style="--minw:${j.steps.length * 160}px;grid-template-columns:repeat(${j.steps.length},minmax(0,1fr))"><canvas aria-hidden="true" data-draw="band" data-j="${j.id}"></canvas>${j.steps.map((s, i) => `<button type="button" class="station" aria-pressed="${i === k}" data-act="step" data-x="${id}:${i}"><span class="n">${s.n}</span><span></span><span class="d">${dtext(j, s, i)}</span></button>`).join('')}</div></section>
  <div class="wrap"><div class="cols"><div class="stack lg">${a}${p}</div><aside class="stack lg"><section class="sect"><h2 class="sr">Facts</h2>${facts([['Pipeline', `<a href="#pipeline-${PIPES[j.pipe] ? j.pipe : 'default'}">${j.pipe}</a>`], ['Started by', esc(j.by) + (j.src ? '<br><span class="quiet">from ' + esc(j.src) + '</span>' : '')], j.runner && ['Runner', `<a href="#runners">${j.runner}</a>`], ['Branch', `<code>jidoka/j_${j.id}</code>`], j.pr && ['Pull request', ext('#' + j.pr)], ['Spend', `<span data-live="cost:${j.id}"></span>${j.budget ? ' of ' + money(j.budget) : ''}`]])}${j.budget && !j.over ? `<div class="meter" aria-hidden="true"><i data-meter="${j.id}"></i></div>` : ''}</section>
    <section class="sect"><h2>What a step can reach</h2><p class="small quiet">${j.runner === 'mac-studio' ? RUNNERS[1].limit : RUNNERS[0].limit}</p></section></aside></div></div>`;
}

/* New job */
function plain(p, repo) {
  const st = PIPES[p].steps, gate = st.find(s => s[1] === 'gate'), chk = st.find(s => ['check', 'test', 'dry-run'].includes(s[0]));
  return [`It stops at <code>${chk[0]}</code> and pushes nothing, if the check fails and the agent cannot fix it.`, gate ? `It waits at <code>${gate[0]}</code> until a person answers.` : '', repo === 'harbor/api' ? 'It merges by itself only when the merge gate rates it low risk and every check passes.' : `A person merges, because ${repo} is in observe mode.`, `It stops at ${money(8)}.`].filter(Boolean);
}
VIEWS.new = {
  title: 'New job', nav: 'jobs',
  render() {
    const d = UI.draft, p = d.pipe || 'default', r = d.repo || 'harbor/api';
    return `<div class="wrap">${head('New job')}<form data-form="new" class="cols"><div class="stack lg"><div class="field" id="pf"><label for="np">What should change?</label><textarea class="input" id="np" style="min-height:176px" placeholder="Return 404, not 500, when a webhook ID does not exist. Add a test." aria-describedby="nph">${esc(d.prompt || '')}</textarea><small id="nph">Say what is wrong now and how you will know that it is right.</small></div>
      <div class="half" style="gap:var(--space-4)">${select('nr', 'Project', REPOS, r)}${select('npipe', 'Pipeline', Object.keys(PIPES), p)}</div>
      <details class="file"><summary>${icon('chev', 'chev')}<span>Agent, budget and runner</span><span class="end">From the pipeline</span></summary><div class="in half" style="gap:var(--space-4)">${select('nh', 'Harness', ['Claude Code', 'Codex', 'Pi', 'Antigravity'], 'Claude Code')}${select('nm', 'Model for implement', ['opus', 'sonnet', 'haiku'], 'opus')}<div class="field"><label for="nb">Budget</label><input class="input num" id="nb" value="$8.00"></div><div class="field"><label for="nl">Runner labels</label><input class="input" id="nl" placeholder="linux, gpu"></div></div></details>
      <div class="row"><button class="btn main act" type="submit">Start job</button>${btn('Save as automation', 'saveauto', { c: 'act' })}<span class="tiny quiet keys"><kbd>⌘ Enter</kbd> starts it</span></div></div>
      <aside class="stack"><h2>What happens</h2><ul class="stack" style="gap:var(--space-3)">${plain(p, r).map(x => `<li class="small">${x}</li>`).join('')}</ul></aside></form></div>
      <section class="bed" aria-label="The steps of ${p}"><div class="wrap" style="padding-block:var(--space-6)"><ol class="plan">${PIPES[p].steps.map(s => `<li class="${s[1] === 'gate' ? 'gate' : ''}" style="color:var(--color-bed-ink)">${s[0]}</li>`).join('')}</ol></div></section>`;
  },
};

/* Sign in */
VIEWS.signin = {
  title: 'Sign in', bare: true,
  render() {
    const bad = UI.badtoken;
    return `<div class="signin"><div class="form"><a class="brand" href="#floor">${MARK}Jidoka</a><div class="stack"><h1>Jidoka runs coding agents on your machines, and stops a job when something is wrong</h1></div>
      <div class="stack">${btn('Continue with GitHub', 'enter', { c: 'main' })}<form data-form="token" class="stack" style="gap:var(--space-2)"><div class="field ${bad ? 'bad' : ''}"><label for="tok">Or sign in with a token</label><div class="row" style="flex-wrap:nowrap"><input class="input" id="tok" type="password" autocomplete="off" ${bad ? 'aria-invalid="true"' : ''} aria-describedby="tokh"><button class="btn" type="submit">Sign in</button></div><small id="tokh">${bad ? 'This token is not valid. Check it, or make one with jidoka token create.' : 'An admin makes one with jidoka token create.'}</small></div></form></div>
      <div class="limits"><strong>What it does not do</strong><p>It does not prove that a change is correct. The merge gate is an agent, so treat its rating as judgment.</p></div></div><div class="bed"><canvas aria-hidden="true" data-draw="signin"></canvas></div></div>`;
  },
};
const MARK = '<svg viewBox="0 0 32 32" fill="currentColor" aria-hidden="true"><path d="M2 4H30V8H2Z"/><path d="M18 8H22V20A9 9 0 0 1 4 20H8A5 5 0 0 0 18 20Z"/><circle cx="6" cy="20" r="4"/></svg>';
