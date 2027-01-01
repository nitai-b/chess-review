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
let saving = false;
let lastPage = true;

const limits = $<HTMLFormElement & { perHour: HTMLSelectElement; cores: HTMLSelectElement }>('#auto');

const history = $<HTMLSelectElement>('#history');
const period = (months: number) => (months === 12 ? 'the last year' : `the last ${months} months`);

/** Selects a value, adding it if the menu lacks it. */
function choose(menu: HTMLSelectElement, value: string, label: string) {
  if (![...menu.options].some((o) => o.value === value)) menu.append(h('option', { value }, label));
  menu.value = value;
}

function showState() {
  const { username, sync } = state;
  $('#heading').textContent = username ? 'Your games' : 'Welcome!';
  $('#player').textContent = username;
  $('#actions').hidden = !username;
  $('#library').hidden = !username;
  $('#account').hidden = !username;
  $('#export').hidden = !username;
  $('#welcome').hidden = !!username && !changing;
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

  const { auto } = state;
  $('#auto-text').textContent = autoStatus(state) || (auto.left ? `${auto.left.toLocaleString()} ${auto.left === 1 ? 'game' : 'games'} not reviewed yet.` : state.history ? 'Every game from the period above is reviewed.' : 'Every game is reviewed.');
  showOlder();
  if (!saving && document.activeElement !== history) choose(history, String(state.history), `Last ${state.history} months`);
  // Leave the menus alone while someone is using them.
  if (saving || limits.contains(document.activeElement)) return;
  choose(limits.perHour, auto.on ? String(auto.perHour) : 'off', `${auto.perHour} an hour`);
  if (limits.cores.options.length !== auto.maxCores) {
    limits.cores.replaceChildren(...Array.from({ length: auto.maxCores }, (_, i) =>
      h('option', { value: String(i + 1) }, i ? `Up to ${i + 1} cores` : 'Light, one core')));
  }
  choose(limits.cores, String(auto.cores), `${auto.cores} cores`);
}

/** Offers the games before the chosen period, at the end of the list. */
function showOlder() {
  const { older, running } = state.sync;
  $('#older').hidden = older === undefined || !lastPage;
  const button = $<HTMLButtonElement>('#load-older');
  button.textContent = older ? `Load older games (${period(older)})` : 'Load all older games';
  button.disabled = running;
}

async function goBack(months: number) {
  saving = true;
  try {
    await api('/history', { method: 'PUT', body: { months } });
    $('#range-error').textContent = listError.textContent = '';
  } catch (e) {
    $('#range-error').textContent = listError.textContent = message(e);
  }
  saving = false;
  history.blur();
  await poll();
}

function reviewCell(g: Game, job: Job | undefined) {
  if (job && job.state !== 'failed') {
    const bar = h('progress', { max: job.total || 1, value: job.done });
    bar.setAttribute('aria-label', 'Review progress');
    return h('div', { className: 'review' }, h('div', { className: 'muted' }, job.state === 'queued' ? 'In line' : 'Reviewing'), bar);
  }
  const me = isUser(g.white, state.username) ? g.white : g.black;
  if (me.accuracy !== null) {
    return h('div', { className: 'review done' }, h('strong', {}, `${Math.round(me.accuracy)}%`), h('div', { className: 'muted' }, 'accuracy'));
  }
  const failed = job?.state === 'failed';
  return h('div', { className: 'review' },
    failed && h('div', { className: 'error', title: job.error }, 'Failed'),
    h('button', { disabled: !!state.engineError, onclick: () => review(g) }, failed ? 'Try again' : 'Review'));
}

function row(g: Game) {
  const white = isUser(g.white, state.username);
  const them = white ? g.black : g.white;
  const result = g.outcome === '1/2-1/2' ? 'Draw' : (g.outcome === '1-0') === white ? 'Won' : 'Lost';
  const side = h('span', { className: `piece ${white ? 'white' : 'black'}`, title: white ? 'You had White' : 'You had Black' });
  side.setAttribute('role', 'img');
  side.setAttribute('aria-label', white ? 'as White' : 'as Black');
  return h('li', { className: 'game' },
    h('div', { className: `result ${{ Won: 'won', Lost: 'lost', Draw: 'drew' }[result]}` }, result),
    h('div', { className: 'opponent' }, side, h('span', {}, h('a', { href: `/game/?id=${g.id}` }, them.name), ' ', h('span', { className: 'muted' }, them.rating || ''))),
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
    $<HTMLButtonElement>('#next').disabled = lastPage = page >= pages;
    showOlder();
    const filtered = [...query.keys()].length > 1;
    const empty = $('#empty');
    empty.hidden = res.total > 0;
    empty.textContent = filtered ? 'No games match these filters.' : state.sync.running ? 'Your games will show up here as they arrive.' : 'This player has no finished games.';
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

async function review(g: Game) {
  try {
    await api(`/games/${g.id}/review`, { method: 'POST', body: { preset: 'standard' } });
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
    await api('/user', { method: 'PUT', body: { username: $<HTMLInputElement>('#username').value.trim(), months: Number($<HTMLSelectElement>('#user-history').value) } });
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
  if (!changing) return;
  choose($('#user-history'), String(state.history), `Last ${state.history} months`);
  $('#username').focus();
});
limits.addEventListener('submit', (e) => e.preventDefault());
limits.addEventListener('change', async (e) => {
  const rate = limits.perHour.value;
  saving = true;
  try {
    await api('/auto', { method: 'PUT', body: { on: rate !== 'off', ...(rate !== 'off' && { perHour: Number(rate) }), cores: Number(limits.cores.value) } });
    $('#auto-error').textContent = '';
  } catch (err) {
    $('#auto-error').textContent = message(err);
  }
  saving = false;
  (e.target as HTMLElement).blur();
  await poll();
});
$('#filter').addEventListener('click', () => {
  const open = filters.classList.toggle('open');
  $('#filter').setAttribute('aria-expanded', String(open));
});
$('#refresh').addEventListener('click', async () => {
  try {
    await api('/sync', { method: 'POST' });
  } catch (e) {
    listError.textContent = message(e);
  }
  await poll();
});
history.addEventListener('change', () => goBack(Number(history.value)));
$('#load-older').addEventListener('click', () => goBack(state.sync.older!));
$('#prev').addEventListener('click', () => { page--; loadGames(); });
$('#next').addEventListener('click', () => { page++; loadGames(); });

let typing: number | undefined;
filters.addEventListener('submit', (e) => e.preventDefault());
filters.addEventListener('input', (e) => {
  clearTimeout(typing);
  page = 1;
  typing = window.setTimeout(loadGames, (e.target as HTMLElement).tagName === 'INPUT' ? 250 : 0);
});

function showChats({ count }: { count: number }) {
  $('#chats').hidden = !count;
  $('#chats-text').textContent = `${count} saved ${count === 1 ? 'chat' : 'chats'}. To delete just one, open its game.`;
}
$('#chats-clear').addEventListener('click', async () => {
  if (!confirm('Delete all your chats? This cannot be undone.')) return;
  try {
    showChats(await api('/chats', { method: 'DELETE' }));
  } catch (e) {
    $('#chats-error').textContent = message(e);
  }
});
api<{ count: number }>('/chats').then(showChats, () => {}); // only a convenience

await poll();
if (location.hash === '#background') $('#background').scrollIntoView(); // it was hidden at first
