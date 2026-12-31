import { $, api, autoStatus, causes, formatDate, h, mark, message, type Conversion, type Game, type Group, type Opening, type Report, type State } from './api';
import { words } from './san';

const filters = $<HTMLFormElement>('#filters');
const more = $<HTMLButtonElement>('#more');
const ENOUGH = 100; // moves a group needs before we draw conclusions from it

const labels: Record<string, string> = {
  opening: 'Opening', middlegame: 'Middlegame', endgame: 'Endgame',
  plenty: 'Over half left', half: '25 to 50% left', quarter: '10 to 25% left', tenth: 'Under 10% left',
  ahead: 'Winning', level: 'Roughly level', behind: 'Losing',
  P: 'Pawn', N: 'Knight', B: 'Bishop', R: 'Rook', Q: 'Queen', K: 'King',
};
const inWords: Record<string, string> = {
  opening: 'in the opening', middlegame: 'in the middlegame', endgame: 'in the endgame',
  plenty: 'with over half your time left', half: 'with 25 to 50% of your time left', quarter: 'with 10 to 25% of your time left', tenth: 'with under 10% of your time left',
  ahead: 'when you are winning', level: 'when the game is level', behind: 'when you are losing',
  P: 'with pawns', N: 'with knights', B: 'with bishops', R: 'with rooks', Q: 'with the queen', K: 'with the king',
};

let request = 0;
let timer: number | undefined;
let state: State | undefined;

const rate = (g: Group) => (g.moves ? (100 * g.slips) / g.moves : 0);
const percent = (v: number) => `${Math.round(v * 100)}%`;

const lessons: Record<string, string> = {
  'hangs-piece': 'keeping your pieces protected', 'loses-material': 'counting an exchange before you start it',
  'misses-material': 'spotting material you can win', 'allows-tactic': 'seeing forks and pins coming',
  'misses-tactic': 'finding forks and pins', 'allows-mate': 'keeping your king safe from mate', 'misses-mate': 'finding checkmates',
};

/** The group that stands out as worst, if one clearly does. */
function standout(groups: Group[]) {
  const solid = groups.filter((g) => g.moves >= ENOUGH).sort((a, b) => rate(b) - rate(a));
  const [worst] = solid;
  const best = solid[solid.length - 1];
  return solid.length > 1 && rate(worst) >= 1.3 * rate(best) && worst.slips >= 10 ? { worst, best } : undefined;
}

/** The one thing to work on, in a sentence or two. */
function showTakeaway(r: Report) {
  const top = r.causes.filter((c) => lessons[c.key]).sort((a, b) => b.count - a.count)[0];
  const when = standout(r.phase);
  $('#takeaway').replaceChildren(...(top?.count >= 5 ? [
    h('h2', {}, `The best thing to work on is ${lessons[top.key]}.`),
    h('p', {}, `It cost you ${top.count.toLocaleString()} times in ${r.reviewed.toLocaleString()} reviewed games.${when ? ` You slip most ${inWords[when.worst.key]}, so slow down there.` : ''}`),
    h('div', { className: 'buttons' }, h('a', { className: 'button primary', href: `/practice/?theme=${top.key}` }, 'Practice this')),
  ] : [h('h2', {}, "I'm still getting to know your game."), h('p', {}, 'Once more of your games are reviewed, I can tell you what to work on.')]));
}

/** One sentence on what stands out, or that nothing does. */
function finding(groups: Group[]): string {
  const solid = groups.filter((g) => g.moves >= ENOUGH);
  if (solid.length < 2) return 'Not enough reviewed moves to compare yet.';
  const found = standout(groups);
  if (!found) return 'No clear difference.';
  const { worst, best } = found;
  return `Most often ${inWords[worst.key]}, least ${inWords[best.key]}.`;
}

function bar(label: string | Node, value: number, max: number, text: string, note: string) {
  return h('div', { className: 'bar' }, h('span', {}, label),
    h('div', { className: 'track' }, value > 0 && h('i', { style: `--v: ${value / max}` }), h('strong', {}, text), h('span', { className: 'muted' }, note)));
}

function chart(title: string, groups: Group[], max: number) {
  return h('div', { className: 'panel chart' }, h('h3', {}, title), h('p', { className: 'muted' }, finding(groups)),
    ...groups.map((g) => (g.moves < 20
      ? bar(labels[g.key], 0, max, '', 'too few moves')
      : bar(labels[g.key], rate(g), max, rate(g).toFixed(1), `${g.moves.toLocaleString()} moves`))));
}

function total(label: string, value: string, detail: string) {
  return h('div', {}, h('dt', {}, label), h('dd', {}, h('strong', {}, value), h('span', { className: 'muted' }, detail)));
}

const conversion = (c: Conversion) => (c.games ? percent(c.good / c.games) : '–');

function openingTable(color: Opening['color'], all: Opening[]) {
  const rows = all.filter((o) => o.color === color);
  const title = color === 'white' ? 'As White' : 'As Black';
  if (!rows.length) return h('div', { className: 'panel none muted' }, `${title}: no opening has enough games yet.`);
  return h('div', { className: 'panel' }, h('table', {}, h('caption', {}, title),
    h('thead', {}, h('tr', {}, ...['Opening', 'Won–drawn–lost', 'Score', 'Accuracy'].map((t) => h('th', { scope: 'col' }, t)))),
    h('tbody', {}, ...rows.map((o) => h('tr', {}, h('th', { scope: 'row' }, o.name), h('td', {}, `${o.wins}–${o.draws}–${o.losses}`),
      h('td', {}, h('strong', {}, percent(o.score))),
      h('td', { title: `${o.reviewed} reviewed` }, o.accuracy === null || o.reviewed < 3 ? '–' : o.accuracy.toFixed(0)))))));
}

function show(r: Report) {
  report = r;
  $('#report').hidden = !r.games;
  $('#empty').hidden = !!r.games;
  if (!r.games) return;
  showTakeaway(r);
  const score = r.games ? (r.wins + r.draws / 2) / r.games : 0;
  $('#totals').replaceChildren(
    total('Games won', percent(r.wins / r.games), `${r.wins.toLocaleString()} of ${r.games.toLocaleString()} games`),
    total('Average accuracy', r.accuracy === null ? '–' : `${Math.round(r.accuracy)}%`, `${r.reviewed.toLocaleString()} reviewed games`),
    total('Winning positions won', conversion(r.winning), `${r.winning.good} of ${r.winning.games} games`),
    total('Losing positions saved', conversion(r.losing), `${r.losing.good} of ${r.losing.games} games`));

  $('#mistakes').hidden = $('#slips').hidden = !r.moves;
  const charts: [string, Group[]][] = [['Part of the game', r.phase], ['Time on your clock', r.clock], ['How you stood', r.situation], ['Piece you moved', r.piece]];
  // One scale for all four, so bars can be compared across them.
  const max = Math.max(...charts.flatMap(([, g]) => g.filter((x) => x.moves >= 20).map(rate)), 0);
  $('#charts').replaceChildren(...charts.map(([title, g]) => chart(title, g, max)));

  const most = Math.max(...r.causes.map((c) => c.count), 0);
  $('#causes').replaceChildren(...r.causes.map((c) => bar(c.count ? h('a', { href: `/practice/?theme=${c.key}` }, causes[c.key]) : causes[c.key], c.count, most, String(c.count), r.slips ? percent(c.count / r.slips) : '')));
  $('#worst').replaceChildren(...r.worst.map((m) => h('li', {}, mark(m.class), h('div', {},
    h('a', { href: `/game/?id=${m.gameId}&ply=${m.ply}` }, `${m.number}${m.color === 'white' ? '.' : '…'} ${m.san}`), ' ', ...words(m.note),
    h('small', { className: 'muted' }, `${percent(m.loss)} win chance lost, against ${m.opponent}, ${formatDate(m.endTime)}`)))));

  $('#openings-note').textContent = `Weakest first, from all ${r.games.toLocaleString()} games. Your average score is ${percent(score)}. Openings with under ${r.minGames} games are left out, and small samples count for less. Accuracy needs 3 reviewed games.`;
  $('#openings').replaceChildren(openingTable('white', r.openings), openingTable('black', r.openings));
  showCoverage();
}

let report: Report | undefined;
function showCoverage() {
  if (!report || !state) return;
  const waiting = state.jobs.filter((j) => j.state !== 'failed');
  const asked = waiting.filter((j) => !j.auto).length;
  const failed = state.jobs.length - waiting.length;
  const text = `${report.reviewed.toLocaleString()} of ${report.games.toLocaleString()} games are reviewed. `;
  $('#coverage-text').textContent = text + (state.engineError || (state.auto.on && autoStatus(state) ? autoStatus(state) : waiting.length
    ? `Reviewing now, ${waiting.length} to go.`
    : failed ? `${failed} could not be reviewed; see the game list.`
    : report.reviewed === report.games ? 'Nothing left to do.' : 'More reviews make this page more reliable.'));
  const progress = $<HTMLProgressElement>('#coverage-bar');
  const running = waiting.find((j) => j.state === 'running');
  progress.hidden = !waiting.length;
  progress.max = running?.total || 1;
  progress.value = running?.done ?? 0;
  more.hidden = state.auto.on; // new reviews arrive by themselves
  more.disabled = !!asked || !!state.engineError || report.reviewed === report.games;
}

async function load() {
  const mine = ++request;
  const query = new URLSearchParams();
  for (const [k, v] of new FormData(filters)) if (v) query.set(k, String(v));
  $('#report').classList.add('loading');
  try {
    const r = await api<Report>(`/patterns?${query}`);
    if (mine !== request) return;
    $('#error').textContent = '';
    show(r);
  } catch (e) {
    if (mine === request) $('#error').textContent = message(e);
  }
  if (mine === request) $('#report').classList.remove('loading');
}

async function poll() {
  clearTimeout(timer);
  try {
    const before = state;
    state = await api<State>('/state');
    if (!state.username) return location.replace('/games/');
    const finished = before?.jobs.some((j) => j.state !== 'failed' && !state!.jobs.some((k) => k.gameId === j.gameId));
    if (!before || finished || before.username !== state.username || (before.sync.running && !state.sync.running)) await load();
    showCoverage();
  } catch (e) {
    $('#error').textContent = message(e);
  }
  const busy = state?.sync.running || state?.jobs.some((j) => j.state !== 'failed');
  clearTimeout(timer);
  timer = window.setTimeout(poll, busy ? 1500 : 10_000);
}

more.addEventListener('click', async () => {
  more.disabled = true;
  try {
    const query = new URLSearchParams({ reviewed: 'no' });
    for (const [k, v] of new FormData(filters)) if (v) query.set(k, String(v));
    const { games } = await api<{ games: Game[] }>(`/games?${query}`);
    for (const g of games.slice(0, 20)) await api(`/games/${g.id}/review`, { method: 'POST', body: { preset: 'standard' } });
  } catch (e) {
    $('#error').textContent = message(e);
  }
  await poll();
});
filters.addEventListener('submit', (e) => e.preventDefault());
filters.addEventListener('change', load);
$('#reset').addEventListener('click', () => { filters.reset(); load(); });

poll();
