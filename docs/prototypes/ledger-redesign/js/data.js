/* Sample data. Times are minutes after 14:12 on Monday 1 June 2026; a negative time is earlier. */
const ORG = 'harbor';
const PIPES = {
  default: { about: 'Clone the repository, have an agent make the change, open a pull request and rate its risk.', jobs: 101, ok: 88, cost: 3.34, steps: [
    ['checkout', 'run', 'checkout.sh', [0.1, 0.3], 0.2], ['implement', 'agent', 'opus', [8, 14], 11], ['check', 'run', 'check.sh', [1, 3], 2],
    ['publish', 'agent', 'sonnet', [0.5, 1], 0.8], ['merge-gate', 'agent', 'haiku', [0.4, 0.9], 0.7], ['merge', 'run', 'jidoka merge', [0.1, 0.3], 0.3]] },
  web: { about: 'The default pipeline with the end-to-end suite in a real browser.', jobs: 44, ok: 88, cost: 3.34, steps: [
    ['checkout', 'run', 'checkout.sh', [0.1, 0.3], 0.2], ['implement', 'agent', 'opus', [9, 16], 12], ['test', 'run', 'npm run e2e', [2, 4], 3],
    ['publish', 'agent', 'sonnet', [0.5, 1], 0.8], ['merge-gate', 'agent', 'haiku', [0.4, 0.9], 0.7], ['merge', 'run', 'jidoka merge', [0.1, 0.3], 0.3]] },
  reviewed: { about: 'A second agent from another vendor reviews the change before the pull request opens.', jobs: 11, ok: 90, cost: 3.47, steps: [
    ['checkout', 'run', 'checkout.sh', [0.1, 0.3], 0.2], ['implement', 'agent', 'opus', [8, 14], 11], ['check', 'run', 'check.sh', [1, 3], 2],
    ['review', 'agent', 'gpt-5-codex', [3, 6], 4], ['revise', 'agent', 'opus', [2, 5], 3], ['publish', 'agent', 'sonnet', [0.5, 1], 0.8], ['merge-gate', 'agent', 'haiku', [0.4, 0.9], 0.7], ['merge', 'run', 'jidoka merge', [0.1, 0.3], 0.3]] },
  'schema-change': { about: 'For changes that touch production data. A person answers before anything runs there.', jobs: 7, ok: 83, cost: 3.11, steps: [
    ['checkout', 'run', 'checkout.sh', [0.1, 0.3], 0.2], ['implement', 'agent', 'opus', [8, 14], 10], ['dry-run', 'run', 'dry-run.sh', [2, 5], 3],
    ['approve-migration', 'gate', 'a person', [0, 0], 0], ['backfill', 'run', 'backfill.sh', [6, 10], 8], ['publish', 'agent', 'sonnet', [0.5, 1], 0.8], ['merge-gate', 'agent', 'haiku', [0.4, 0.9], 0.7], ['merge', 'run', 'jidoka merge', [0.1, 0.3], 0.3]] },
};

/* mk(id, title, repo, pipeline, state, start, durations of the steps so far, more) */
function mk(id, title, repo, pipe, state, start, durs, more) {
  const steps = PIPES[pipe].steps.map(s => ({ n: s[0], kind: s[1], who: s[2], use: s[3], dur: s[4], s: null, e: null }));
  let t = start;
  durs.forEach((d, i) => { steps[i].s = t; if (d !== null) { t += d; steps[i].e = t; } });
  return Object.assign({ id, title, repo: ORG + '/' + repo, pipe, state, start, steps, by: 'mlindqvist', src: 'Web', cost: 1.4, budget: 8, runs: 1, risk: 'low', fx: null }, more);
}

const JOBS = [
  mk('4e1c', 'Backfill the customer region column before the EU split', 'api', 'schema-change', 'gate', -62, [0.2, 13, 4.8, null], { by: 'deploy-bot', src: 'API', cost: 2.18, runner: 'build-02', risk: 'high' }),
  mk('91bd', 'Show retry counts on the webhook deliveries table', 'web', 'default', 'held', -71, [0.2, 9.6, 1.8, 0.8, 0.7, null], { by: 'priya', src: 'Linear WEB-913', cost: 2.71, pr: 1287, risk: 'medium', runner: 'build-02' }),
  mk('c07a', 'Round invoice totals the same way on every line', 'api', 'default', 'failed', -39, [0.2, 13.1, null], { cost: 2.94, failAt: -21, runner: 'mac-studio' }),
  mk('2f6d', 'Add cursor pagination to the invoices endpoint', 'api', 'default', 'running', -6, [0.2, null], { by: 'priya', src: 'Linear API-482', cost: 1.12, runner: 'mac-studio' }),
  mk('b38e', 'Rate limit the password reset endpoint', 'api', 'default', 'ci', -19, [0.2, 11.4, 2.1, 0.8, 0.6, 0.2], { by: 'omar', src: 'Linear API-490', cost: 2.03, pr: 2056, ciEnd: 5, runner: 'build-02' }),
  mk('70aa', 'Migrate the settings form to the shared validation schema', 'web', 'reviewed', 'queued', null, [], { cost: 0, queuedAt: -11, needs: 'codex' }),
];
const MORE = [
  mk('d510', 'Sign the release artifacts in the release workflow', 'api', 'default', 'push', -48, [0.2, 9, 1.6, null], { by: 'omar', cost: 1.94, runner: 'build-02', risk: 'high' }),
  mk('5c19', 'Replace the date library in the whole web app', 'web', 'web', 'failed', -160, [0.2, null], { cost: 8.11, over: true, failAt: -128, runner: 'build-02' }),
  mk('8aa0', 'Move every service to the new audit log', 'api', 'default', 'gate', -90, [0.2, 6, null], { linked: true, by: 'mlindqvist', cost: 1.32, runner: 'build-02' }),
  mk('f201', 'Speed up the invoice search', 'api', 'default', 'held', -190, [0.2, 12, 2, 0.8, 0.7, null], { fork: 'f1c8', pr: 2049, cost: 2.6, risk: 'low', runner: 'mac-studio' }),
  mk('3b02', 'Rename the legacy billing_v1 tables', 'api', 'default', 'cut', -3170, [0.2, null], { by: 'deploy-bot', src: 'API', cost: 0.62, failAt: -3165 }),
];
/* A gate that the plan job waits at */
MORE[2].steps.splice(2, 0, { n: 'approve-plan', kind: 'gate', who: 'a person', use: [0, 0], dur: 0, s: -83.8, e: null });
MORE[2].steps[3].s = null;

const DONE = [
  ['e774', 'Return 404 instead of 500 for unknown webhook IDs', 'api', 2041, -178, 'low', 'mlindqvist', 2.31, 27, 'Jidoka'],
  ['a1f3', 'Update minor and patch dependencies', 'web', 1291, -252, 'low', 'weekly-deps', 3.02, 31, 'mlindqvist'],
  ['bb20', 'Explain retries on the webhooks page', 'docs', 412, -296, 'low', 'docs-sync', 0.88, 9, 'jchen'],
  ['9c44', 'Stop the export when the file is empty', 'api', 2038, -330, 'low', 'omar', 1.95, 18, 'Jidoka'],
  ['de61', 'Keep the filter when a person goes back to the list', 'web', 1290, -371, 'medium', 'jchen', 2.77, 24, 'jchen'],
  ['71ac', 'Give each export job its own timeout', 'api', 2036, -402, 'low', 'omar', 2.14, 19, 'Jidoka'],
  ['c5e0', 'Name the field in each validation error', 'api', 2035, -447, 'low', 'mlindqvist', 1.71, 16, 'Jidoka'],
  ['40fd', 'Remove the old search flag', 'api', 2033, -498, 'low', 'jchen', 1.22, 12, 'Jidoka'],
  ['e21b', 'Read the retry limit from the config file', 'api', 2032, -560, 'low', 'omar', 1.88, 17, 'Jidoka'],
  ['0b97', 'Correct the time zone in the nightly report', 'api', 2030, -633, 'low', 'mlindqvist', 2.05, 21, 'Jidoka'],
].map(d => ({ id: d[0], title: d[1], repo: ORG + '/' + d[2], pr: d[3], at: d[4], risk: d[5], by: d[6], cost: d[7], took: d[8], who: d[9], state: 'merged', pipe: d[2] === 'web' ? 'web' : 'default' }));

const POOL = ['Send the locale with every receipt email', 'Close idle database connections after a deploy', 'Add a test for the empty cart', 'Show the plan name on the usage page', 'Log the request ID with each payment error', 'Drop the unused thumbnail job'];

const TRANSCRIPT = [
  [-5.7, 'said', 'I start with the list handler and its tests, to see how the other endpoints page.'],
  [-5.4, 'Read', 'internal/invoices/handler.go'],
  [-5.1, 'Read', 'internal/customers/handler.go'],
  [-4.2, 'said', 'Customers already pages with an opaque cursor. I use the same shape here, so clients see one pattern.'],
  [-3.6, 'Edit', 'internal/invoices/handler.go'],
  [-2.4, 'Edit', 'internal/invoices/store.go'],
  [-1.2, 'Run', 'go test ./internal/invoices/...'],
  [-0.8, 'said', 'Two tests fail, because the total was in the old response. I check who reads it.'],
];
const NEXTLINES = [
  ['Search', '"total_count" in web/src'], ['said', 'Nothing in the web app reads the total. I remove it, and I say so in the pull request.'],
  ['Edit', 'internal/invoices/handler_test.go'], ['Run', 'go test ./internal/invoices/...'], ['said', 'All 41 tests pass. I add one for a cursor that points past the end.'],
  ['Edit', 'internal/invoices/handler_test.go'], ['Run', 'go vet ./...'], ['Read', 'docs/api/invoices.md'], ['Edit', 'docs/api/invoices.md'], ['Run', 'go test ./...'],
];

const RUNNERS = [
  { n: 'build-02', kind: 'Docker', iso: 2, slots: 4, labels: ['linux', 'amd64'], har: ['Claude Code'], seen: '3s ago',
    limit: 'Keys stay in the runner’s proxy. A step can still spend on a model key while its run lasts.' },
  { n: 'mac-studio', kind: 'Local, with the sandbox', iso: 1, slots: 2, labels: ['macos', 'arm64'], har: ['Claude Code'], seen: '1s ago',
    limit: 'Keys stay in the runner’s proxy. A step shares the machine’s kernel, and can spend on a model key while its run lasts.' },
  { n: 'ci-runner-old', kind: 'Local, no sandbox', iso: 0, slots: 1, labels: ['linux'], har: ['Claude Code', 'Codex'], seen: '1d 20h ago', off: true,
    limit: 'A step runs as the runner’s own user, so it can read the runner’s files and process. Turn on the sandbox or step_users.' },
];
const ISO = ['none', 'process', 'container', 'gvisor', 'microvm'];

const AGENTS = [
  ['implement', 'Claude Code', 'opus', 'high', 'All 4 pipelines', 154, 174, '12m 22s'], ['fix-checks', 'Claude Code', 'opus', 'medium', 'All 4 pipelines', 21, 31, '3m 40s'],
  ['review', 'Codex', 'gpt-5-codex', 'high', 'reviewed', 11, 12, '4m 05s'], ['revise', 'Claude Code', 'opus', 'medium', 'reviewed', 10, 11, '2m 51s'],
  ['publish', 'Claude Code', 'sonnet', 'low', 'All 4 pipelines', 154, 155, '41s'], ['merge-gate', 'Claude Code', 'haiku', 'medium', 'All 4 pipelines', 126, 126, '38s'],
];
const AUTOS = [
  { n: 'nightly-e2e', repo: 'web', pipe: 'web', at: [2.5], when: 'Every day at 02:30', next: 'Tomorrow, 02:30', last: 'stop', lastw: 'Failed: 2 of 32 tests', file: true, on: true, p: 'Run the end-to-end suite against main. If a test fails because of a real bug, fix the bug.' },
  { n: 'docs-sync', repo: 'docs', pipe: 'default', at: [9], when: 'Monday to Friday at 09:00', next: 'Tomorrow, 09:00', last: 'done', lastw: 'Merged #412', on: true, p: 'Compare the API docs with the handlers that changed since yesterday, and correct the docs.' },
  { n: 'stale-branches', repo: 'api', pipe: 'default', at: [0.25, 6.25, 12.25, 18.25], when: 'Every 6 hours, Monday to Friday', next: 'Today, 18:15', last: 'done', lastw: 'Done, with no change', on: true, p: 'List branches with no commit in 30 days, and write a report. Delete nothing.' },
  { n: 'weekly-deps', repo: 'web', pipe: 'default', at: [9], when: 'Monday at 09:00', next: 'Monday 8 June, 09:00', last: 'done', lastw: 'Merged #1291', file: true, on: true, p: 'Update minor and patch dependencies. Skip major versions. Run the type checker.' },
  { n: 'triage-sentry-errors', repo: 'api', pipe: 'default', at: [], when: 'Only when a person starts it', next: 'None', last: 'none', lastw: 'Never ran', on: true, p: 'Look at the five most frequent new errors in Sentry this week. For each one, find the cause.' },
];
const EVALS = [
  { id: '9b20e41', what: 'implement.md asks for a failing test first', by: 'mlindqvist', when: 'Today, 13:46', jobs: 20, ended: 14, live: [11, 9, 1150, 2.80], cand: [13, 10, 1420, 3.35], n: 14 },
  { id: 'c41d9e0', what: 'merge-policy.md names config files as medium risk', by: 'mlindqvist', when: '30 May', jobs: 30, ended: 30, live: [24, 18, 1320, 3.10], cand: [27, 21, 1290, 3.30], n: 30 },
  { id: '77ab012', what: 'implement.md on sonnet in place of opus', by: 'jkato', when: '27 May', jobs: 30, ended: 30, live: [25, 19, 1260, 2.90], cand: [21, 15, 1100, 2.40], n: 30 },
];
/* day of the month, runs that succeeded, runs that failed, pull requests merged, spend */
const DAYS = [['3 May', 2, 0, 0, 7.41], ['4 May', 9, 0, 7, 29.87], ['5 May', 6, 0, 4, 19.94], ['6 May', 8, 1, 6, 27.62], ['7 May', 7, 0, 5, 22.74], ['8 May', 7, 2, 6, 26.6], ['9 May', 0, 0, 0, 0.86], ['10 May', 1, 0, 0, 3.89], ['11 May', 3, 2, 2, 12.99], ['12 May', 7, 2, 6, 25.73], ['13 May', 2, 2, 1, 9.32], ['14 May', 6, 0, 5, 20.44], ['15 May', 11, 0, 10, 36.42], ['16 May', 2, 0, 1, 7.05], ['17 May', 3, 0, 2, 10.08], ['18 May', 7, 0, 6, 22.82], ['19 May', 8, 1, 6, 28.48], ['20 May', 7, 0, 5, 23.61], ['21 May', 9, 0, 7, 29.87], ['22 May', 6, 0, 4, 19.94], ['23 May', 1, 0, 0, 3.53], ['24 May', 2, 0, 0, 6.55], ['25 May', 7, 2, 6, 26.6], ['26 May', 3, 2, 2, 13.42], ['27 May', 7, 2, 6, 26.16], ['28 May', 3, 0, 2, 12.99], ['29 May', 7, 2, 6, 25.73], ['30 May', 0, 0, 0, 0], ['31 May', 2, 0, 1, 7.48], ['Today', 11, 2, 10, 36.42]];

const PEOPLE = [['Maya Lindqvist', 'mlindqvist', 'Admin', 'Now', 1], ['Jin Chen', 'jchen', 'Member', 'Yesterday'], ['Omar Haddad', 'omar', 'Member', '39m ago'], ['Priya Raman', 'priya', 'Viewer', '3d ago'], ['Tobias Voss', 'tvoss', 'Member', 'Turned off 2 May', 2]];
const TOKENS = [['build-02', 'Runner', 'Takes work and reports on its own runs', '3s ago'], ['mac-studio', 'Runner', 'Takes work and reports on its own runs', '1s ago'], ['ci-runner-old', 'Runner', 'Takes work and reports on its own runs', '1d 20h ago'], ['deploy-bot', 'Run', 'Starts jobs, answers gates, reads', '1h ago'], ['grafana', 'Read', 'Reads jobs and figures', '5m ago']];
/* The job that plans work across repositories has a pipeline of its own. */
{
  const j = MORE.find(m => m.id === '8aa0'), s = (n, kind, who, use, dur, a, b) => ({ n, kind, who, use, dur, s: a, e: b });
  j.pipe = 'split-work';
  j.steps = [s('checkout', 'run', 'checkout.sh', [0.1, 0.3], 0.2, -90, -89.8), s('plan', 'agent', 'opus', [4, 9], 6, -89.8, -83.8), s('approve-plan', 'gate', 'a person', [0, 0], 0, -83.8, null), s('start-jobs', 'run', 'trigger', [0.1, 0.2], 0.1, null, null)];
}
