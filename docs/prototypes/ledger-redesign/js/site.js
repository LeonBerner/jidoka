/* The landing page of the public site. It uses the colours, the type, the thread and the cord of the app.
   The real page is static: the thread there is a drawing, and it works without a script. */
{
const DOCS = 'https://leonberner.github.io/jidoka/docs/', REPO = 'https://github.com/LeonBerner/jidoka';
const INSTALL = 'curl -fsSL https://raw.githubusercontent.com/LeonBerner/jidoka/main/install.sh | sh';
const LINE = [['checkout', 'Clones your repository'], ['implement', 'An agent makes the change and tests it'], ['check', 'Runs your checks'], ['publish', 'Opens one pull request'], ['merge-gate', 'An agent rates the risk'], ['merge', 'Code applies the merge rule']];
const OUT = {
  fail: { b: 'A check fails', s: 'failed', at: 2, fx: 'snap', w: 'Stopped', cord: 'stop', t: 'The agent’s fix failed too, so Jidoka pushes nothing.' },
  risk: { b: 'The change is risky', s: 'held', at: 5, fx: 'slack', w: 'Waits for a person', cord: 'wait', t: 'The change is high risk, so its pull request stays open for a person.' },
  pass: { b: 'Everything passes', s: 'merged', at: 6, fx: '', w: 'Merged', cord: '', t: 'The change is low risk, its checks passed and auto-merge is on.' },
};
window.SITE = { out: 'fail', job: null };
window.siteOutcome = function (k, moves) {
  const o = OUT[k]; SITE.out = k;
  SITE.job = { state: o.s, failAt: 0, steps: LINE.map((l, i) => ({ n: l[0], s: i <= o.at ? 0 : null, e: i < o.at ? 1 : null, dur: 1 })) };
  if (moves && o.fx) fx(SITE.job, o.fx);
};
siteOutcome('fail');
const shot = (n, alt, cap) => `<figure class="shot">${['light', 'dark'].map(t => `<img class="${t} desk" src="img/${n}-${t}.jpg" width="1280" height="800" loading="lazy" alt="${esc(alt)}"><img class="${t} hand" src="img/${n}-phone-${t}.jpg" width="390" height="700" loading="lazy" alt="${esc(alt)}">`).join('')}<figcaption>${cap}</figcaption></figure>`;
const out = (txt, href, c) => `<a class="btn ${c || ''}" href="${href}">${txt}</a>`;
const GATE = `extends: default

steps:
  - name: dry-run
    after: check
    run: dry-run.sh

  - name: approve-migration
    after: check
    gate:
      message: Apply this backfill to production?
      timeout: 24h
      details: plan.md`;
const REACH = [
  ['Your laptop or VM', 'Nothing', 'Everything that the user of the runner can read and write'],
  ['The same, with the sandbox', 'Seatbelt on macOS, bubblewrap on Linux', 'The gaps that the guide lists. A kernel exploit gets out'],
  ['Docker', 'A container for each run', 'The network. A kernel exploit gets out'],
  ['Docker with gVisor', 'The same container, under gVisor', 'The network'],
  ['Kubernetes', 'A gVisor job for each run, behind a proxy', 'The hosts that you allow, so data can leave through them'],
];
VIEWS.site = {
  title: 'Landing page', bare: true, site: true,
  render() {
    const o = OUT[SITE.out], word = i => (i < o.at ? 'Done' : i === o.at ? o.w : 'Not reached');
    return `<div class="site">
    <section class="first"><h1 tabindex="-1">Jidoka runs coding agents on your machines, and stops a job when something is wrong</h1>
      <div><p class="lead">Every job follows the same steps. When a check fails and the agent cannot fix it, Jidoka pushes nothing. When a change is risky, its pull request waits for a person.</p>
      <div class="row">${out('Get started', DOCS + 'quick-start/', 'main')}${out('View on GitHub', REPO)}</div></div></section>

    <section class="bed oneline" aria-labelledby="s-line"><div class="linehead"><div><h2 id="s-line">One job, step by step</h2><p>This is an example with the default pipeline. Pick what happens.</p></div>
      <div class="seg" role="group" aria-label="What happens to the job">${Object.entries(OUT).map(([k, v]) => `<button type="button" data-act="outcome" data-x="${k}" aria-pressed="${k === SITE.out}">${v.b}</button>`).join('')}</div></div>
      <div class="thread"><canvas aria-hidden="true" data-draw="site"></canvas><ol>${LINE.map((l, i) => `<li class="station ${i === o.at ? 'at' : i > o.at ? 'off' : ''}"><code>${l[0]}</code><span class="gap"></span><strong>${word(i)}</strong><p>${l[1]}</p></li>`).join('')}</ol></div>
      <p class="ends" role="status">${glyph(STATE[o.s][0])}<strong>${o.w}</strong><span>${o.t}</span></p></section>

    <section class="two" aria-label="What Jidoka does, and what it does not do"><div><h2>What it does</h2><ul>
      <li>It runs each job on a machine that you control: a laptop, a VM, Docker or Kubernetes.</li><li>It runs your checks as a step, so an agent cannot skip them.</li><li>It opens one pull request for each job, and shows the whole team which jobs wait for a person.</li><li>It keeps every job when the control plane restarts.</li></ul></div>
      <div><h2>What it does not do</h2><ul>
      <li>It is not an agent. It runs Claude Code, Codex, Pi or Antigravity.</li><li>It does not prove that a change is correct. The merge gate is an agent, so treat its rating as judgment.</li><li>It does not isolate a step on your own machine, unless you turn on the sandbox or <code>step_users</code>.</li><li>It does not keep old formats, so an update can break your configuration.</li></ul></div>
      <p class="name">Jidoka is Toyota’s word for a machine that stops itself when something goes wrong, so that a person comes to look. It comes from a loom that stopped when a thread broke.</p></section>

    <section class="part" aria-labelledby="s-steps"><div><h2 id="s-steps">You define the steps, and you decide what merges</h2>
      <p>A pipeline is a list of steps in a YAML file in your repository. This one adds a gate, and the job waits there until a person answers.</p>
      <p>The merge gate rates the risk of each pull request. It is an agent, so its rating is judgment, not proof. A person merges, unless you turn on auto-merge for low-risk changes.</p>
      <p><a href="${DOCS}pipelines/">Read about pipelines</a> <a href="${DOCS}merging/">Read about merging</a></p></div>
      <pre tabindex="0" aria-label="A pipeline with a gate"><code>${esc(GATE)}</code></pre></section>
    <section class="wide">${shot('gate', 'A job in the web app that waits at the gate approve-migration. Its thread hangs slack, above the question, the change and the buttons Approve, Send back and Deny.', 'A gate like this one in the web app, with sample data')}</section>

    <section class="part flat" aria-labelledby="s-reach"><div><h2 id="s-reach">Where it runs, and what a step can reach</h2>
      <p>A runner connects out to the control plane, so it needs no open port.</p>
      <p>A step gets a placeholder for each key that you list. On your own machine without the sandbox or <code>step_users</code>, a step can still read the files of the runner. On any runner, it can spend on a key while it runs, so set a limit with your provider.</p>
      <p><a href="${DOCS}security/#trust-model">Read the trust model</a></p></div>
      <table class="reach"><thead><tr><th>Where a step runs</th><th>What holds it in</th><th>What it can still reach</th></tr></thead><tbody>${REACH.map(r => `<tr><th scope="row">${r[0]}</th><td data-l="Held by">${r[1]}</td><td data-l="Can reach">${r[2]}</td></tr>`).join('')}</tbody></table></section>

    <section class="part flat" aria-labelledby="s-team"><div><h2 id="s-team">One place for the team</h2></div><p class="lead">Everyone sees each live job as a thread on the same loom. A job that needs a person is at the top, and the cord counts them.</p></section>
    <section class="wide">${shot('floor', 'The first page of the web app. Each live job is a thread from left to right. One is broken, two hang slack, and the others run.', 'The floor in the web app, with sample data')}</section>

    <section class="part flat" aria-labelledby="s-not"><div><h2 id="s-not">When not to use Jidoka</h2></div><ul class="ruled">
      <li>You run one agent on one laptop. The agent alone is enough.</li><li>You want a hosted service.</li><li>You need loops, branches or parallel steps in one pipeline.</li><li>You run code that you do not trust, and you cannot use gVisor.</li><li>You need a format that does not change.</li></ul></section>

    <section class="part flat" aria-labelledby="s-with"><div><h2 id="s-with">Works with</h2></div><dl class="with"><div><dt>Coding agents</dt><dd>Claude Code, Codex, Antigravity, Pi</dd></div><div><dt>Repositories</dt><dd>GitHub, Forgejo</dd></div><div><dt>Issues</dt><dd>GitHub, Forgejo, Linear</dd></div></dl></section>

    <section class="part flat last" aria-labelledby="s-install"><div><h2 id="s-install">Install Jidoka</h2></div><div class="stack"><p>This command installs the latest release on Linux or macOS.</p>
      <div class="cmd"><pre tabindex="0"><code>${esc(INSTALL)}</code></pre>${btn('Copy', 'copy', { x: INSTALL, i: 'copy' })}</div>
      <p>Then follow the <a href="${DOCS}quick-start/">quick start</a> to run your first job. Jidoka is early access: an update can break your configuration.</p></div></section>
    <footer class="foot"><nav aria-label="Footer"><a href="${DOCS}">Docs</a><a href="${REPO}">GitHub</a><a href="${DOCS}security/">Security</a><a href="${REPO}/blob/main/LICENSE">MIT License</a></nav></footer></div>`;
  },
};
/* The header is the beam of the app at the size of a page, and the same cord hangs from it. */
window.siteRail = () => { const o = OUT[SITE.out]; return `<div class="rail siterail"><a class="brand" href="#site">Jidoka</a><nav aria-label="Main"><a href="${DOCS}">Docs</a><a href="${REPO}">GitHub</a></nav></div><div class="cord still-cord" data-s="${o.cord}" aria-hidden="true"><svg viewBox="0 0 56 320"><path class="rope" d="M42 -120V282A14 14 0 0 1 14 282V276"/></svg><svg viewBox="0 0 56 320"><circle class="ball" cx="14" cy="274" r="13"/><text x="14" y="279">${o.cord ? 1 : 0}</text></svg></div>`; };
}
