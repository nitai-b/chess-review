import { $, api, autoStatus, formatDate, formatTimeControl, h, isUser, message, type Game, type Job, type State } from './api';

const filters = $<HTMLFormElement>('#filters');
const list = $<HTMLOListElement>('#games');
const listError = $('#list-error');
const userForm = $<HTMLFormElement>('#user-form');

let state: State;
let games: Game[] = [];
let page = 1;
let request = 0;
let timer: number | undefined;
let changing = false;

function showState() {
  const { username, sync } = state;
  $('#heading').textContent = username ? `${username}'s games` : 'Chess review';
  $('#actions').hidden = !username;
  $('#library').hidden = !username;
  userForm.hidden = !!username && !changing;
  const warning = $('#engine-error');
  warning.hidden = !state.engineError;
  warning.textContent = state.engineError;

  let text = '';
  if (sync.running) text = sync.total ? `Importing from chess.com: month ${Math.min(sync.done + 1, sync.total)} of ${sync.total}` : 'Checking chess.com…';
  else if (sync.error) text = `Import stopped: ${sync.error}`;
  else if (sync.at) text = sync.added ? `${sync.added} new ${sync.added === 1 ? 'game' : 'games'} imported` : 'Up to date';
  const el = $('#sync');
  if (el.textContent !== text) el.textContent = text;
  el.classList.toggle('error', !!sync.error);
  $<HTMLButtonElement>('#refresh').disabled = sync.running;

  const auto = autoStatus(state);
  $('#auto').hidden = !username || !auto;
  $('#auto-text').textContent = auto;
  $('#auto-toggle').textContent = state.auto.on ? 'Turn off' : 'Turn on';
  $('#bulk').hidden = state.auto.on; // they come first by themselves
}

function reviewCell(g: Game, job: Job | undefined) {
  if (job && job.state !== 'failed') {
    const bar = h('progress', { max: job.total || 1, value: job.done });
    bar.setAttribute('aria-label', 'Review progress');
    return h('div', { className: 'review' }, h('div', { className: 'muted' }, job.state === 'queued' ? 'In line' : 'Reviewing'), bar);
  }
  const me = isUser(g.white, state.username) ? g.white : g.black;
  if (me.accuracy !== null) {
    return h('div', { className: 'review done' }, h('strong', {}, me.accuracy.toFixed(1)), h('div', { className: 'muted' }, 'accuracy'));
  }
  const failed = job?.state === 'failed';
  return h('div', { className: 'review' },
    failed && h('div', { className: 'error', title: job.error }, 'Failed'),
    h('button', { disabled: !!state.engineError, onclick: () => review([g]) }, failed ? 'Try again' : 'Review'));
}

function row(g: Game) {
  const white = isUser(g.white, state.username);
  const them = white ? g.black : g.white;
  const result = g.outcome === '1/2-1/2' ? 'Draw' : (g.outcome === '1-0') === white ? 'Won' : 'Lost';
  const side = h('span', { className: `piece ${white ? 'white' : 'black'}`, title: white ? 'You had White' : 'You had Black' });
  side.setAttribute('role', 'img');
  side.setAttribute('aria-label', white ? 'as White' : 'as Black');
  return h('li', { className: 'game' },
    h('div', { className: 'result' }, side, result),
    h('div', { className: 'opponent' }, h('a', { href: `/game/?id=${g.id}` }, them.name), ' ', h('span', { className: 'muted' }, `(${them.rating})`)),
    h('div', { className: 'opening muted', title: g.opening }, g.opening),
    h('div', { className: 'when muted' }, h('div', {}, formatDate(g.endTime)), h('div', {}, formatTimeControl(g.timeControl))),
    reviewCell(g, state.jobs.find((j) => j.gameId === g.id)));
}

/** Redraws only the rows whose content changed, so focus and hover survive. */
function showGames() {
  const rows = games.map(row);
  if (rows.length !== list.children.length) return list.replaceChildren(...rows);
  rows.forEach((r, i) => {
    if (!r.isEqualNode(list.children[i])) list.children[i].replaceWith(r);
  });
}

async function loadGames() {
  const mine = ++request;
  const query = new URLSearchParams({ page: String(page) });
  for (const [k, v] of new FormData(filters)) if (v) query.set(k, String(v).trim());
  try {
    const res = await api<{ games: Game[]; total: number; pageSize: number }>(`/games?${query}`);
    if (mine !== request) return;
    listError.textContent = '';
    games = res.games;
    showGames();
    const pages = Math.max(1, Math.ceil(res.total / res.pageSize));
    $('#page').textContent = `Page ${page} of ${pages}, ${res.total.toLocaleString()} games`;
    $<HTMLButtonElement>('#prev').disabled = page <= 1;
    $<HTMLButtonElement>('#next').disabled = page >= pages;
    const filtered = [...query.keys()].length > 1;
    const empty = $('#empty');
    empty.hidden = res.total > 0;
    empty.textContent = filtered ? 'No games match these filters.' : state.sync.running ? 'Your games will show up here as they arrive.' : 'This player has no finished games.';
    $<HTMLButtonElement>('#bulk').disabled = !!state.engineError || !games.some((g) => g.white.accuracy === null);
  } catch (e) {
    if (mine === request) listError.textContent = message(e);
  }
}

async function poll() {
  clearTimeout(timer);
  try {
    const before = state;
    state = await api<State>('/state');
    showState();
    const finished = before?.jobs.some((j) => j.state !== 'failed' && !state.jobs.some((k) => k.gameId === j.gameId));
    const imported = before && (before.sync.added !== state.sync.added || before.sync.running !== state.sync.running || before.sync.at !== state.sync.at);
    if (state.username && (!before || finished || imported || before.username !== state.username)) await loadGames();
    else showGames();
  } catch (e) {
    $('#sync').textContent = message(e);
  }
  const busy = state?.sync.running || state?.jobs.some((j) => j.state !== 'failed');
  clearTimeout(timer);
  timer = window.setTimeout(poll, busy ? 1000 : 10_000);
}

async function review(which: Game[]) {
  try {
    for (const g of which) await api(`/games/${g.id}/review`, { method: 'POST', body: { preset: 'standard' } });
    listError.textContent = '';
  } catch (e) {
    listError.textContent = message(e);
  }
  await poll();
}

userForm.addEventListener('submit', async (e) => {
  e.preventDefault();
  const button = userForm.querySelector('button')!;
  const error = $('#user-error');
  button.disabled = true;
  error.textContent = '';
  try {
    await api('/user', { method: 'PUT', body: { username: $<HTMLInputElement>('#username').value.trim() } });
    changing = false;
    page = 1;
    filters.reset();
    games = [];
    await poll();
  } catch (err) {
    error.textContent = message(err);
  }
  button.disabled = false;
});

$('#change').addEventListener('click', () => {
  changing = !changing;
  showState();
  if (changing) $('#username').focus();
});
$('#auto-toggle').addEventListener('click', async () => {
  try {
    await api('/auto', { method: 'PUT', body: { on: !state.auto.on } });
  } catch (e) {
    listError.textContent = message(e);
  }
  await poll();
});
$('#refresh').addEventListener('click', async () => {
  try {
    await api('/sync', { method: 'POST' });
  } catch (e) {
    listError.textContent = message(e);
  }
  await poll();
});
$('#bulk').addEventListener('click', () => review(games.filter((g) => g.white.accuracy === null).slice(0, 10)));
$('#prev').addEventListener('click', () => { page--; loadGames(); });
$('#next').addEventListener('click', () => { page++; loadGames(); });

let typing: number | undefined;
filters.addEventListener('submit', (e) => e.preventDefault());
filters.addEventListener('input', (e) => {
  clearTimeout(typing);
  page = 1;
  typing = window.setTimeout(loadGames, (e.target as HTMLElement).tagName === 'INPUT' ? 250 : 0);
});

poll();
