import type { DrawShape } from '@lichess-org/chessground/draw';
import type { Key } from '@lichess-org/chessground/types';
import { Chess, type Square } from 'chess.js';
import { $, api, causes, formatDate, h, message, type Idea, type State } from './api';
import { createBoard, destinations, ideaView, playOut, squares } from './board';

interface Puzzle {
  gameId: number; ply: number; fen: string; lastMove?: string; color: 'white' | 'black'; number: number;
  played: string; opponent: string; endTime: number; streak: number; attempts: number;
}
interface Counts { due: number; fresh: number; learned: number; total: number }
interface Verdict {
  correct: boolean; best: boolean; note?: string; threat?: Idea; better?: Idea;
  played?: { note: string; threat?: Idea };
}

const coach = $('#coach');
const filter = $<HTMLSelectElement>('#theme-filter');
const error = $('#error');
const ground = createBoard($('#board'), (from, to) => attempt(from, to));

let puzzle: Puzzle | undefined;
let tried = false; // only the first attempt counts
let request = 0;

for (const [key, label] of Object.entries(causes)) filter.append(h('option', { value: key }, label));
filter.value = new URLSearchParams(location.search).get('theme') ?? '';
if (filter.selectedIndex < 0) filter.value = '';

/** Shows a position. Only an open question lets the pieces move. */
function show(fen: string, options: { last?: string; open?: boolean; shapes?: DrawShape[] } = {}) {
  const chess = new Chess(fen);
  const turn = chess.turn() === 'w' ? 'white' : 'black';
  ground.set({
    fen, orientation: puzzle!.color, turnColor: turn, check: chess.inCheck(),
    lastMove: options.last ? squares(options.last) : undefined,
    movable: { color: options.open ? turn : undefined, dests: options.open ? destinations(chess) : new Map() },
    drawable: { autoShapes: options.shapes ?? [] },
  });
}

const arrow = (uci: string, brush: string): DrawShape => ({ orig: squares(uci)[0], dest: squares(uci)[1], brush });
const side = (p: Puzzle) => (p.color === 'white' ? 'White' : 'Black');
const buttons = (...all: Node[]) => h('div', { className: 'buttons' }, ...all);
const button = (label: string, onclick: () => void, primary = false) => h('button', { onclick, className: primary ? 'primary' : '' }, label);
const headline = (text: string, tone = '') => h('div', { className: 'headline' }, h('span', { className: tone }, text));
const played = (p: Puzzle) => `${p.number}${p.color === 'white' ? '.' : '…'} ${p.played}`;

function ask() {
  const p = puzzle!;
  show(p.fen, { last: p.lastMove, open: true });
  coach.replaceChildren(
    headline(`Find a better move for ${side(p)}`),
    h('p', {}, `You played ${played(p)} here against ${p.opponent} on ${formatDate(p.endTime)}.`),
    h('p', { className: 'muted' }, p.attempts === 0 ? 'New position' : p.streak ? `Solved ${p.streak} ${p.streak === 1 ? 'time' : 'times'} in a row` : 'You missed this one last time'),
    buttons(button('Show the answer', () => answer(''))));
}

async function attempt(from: Key, to: Key) {
  const p = puzzle!;
  const chess = new Chess(p.fen);
  const m = chess.move({ from: from as Square, to: to as Square, promotion: 'q' });
  show(chess.fen(), { last: m.lan });
  coach.replaceChildren(headline(`Checking ${m.san}…`));
  await answer(m.lan, m.san, chess.fen());
}

async function answer(uci: string, san = '', fen = '') {
  const p = puzzle!;
  error.textContent = '';
  let v: Verdict;
  try {
    v = await api<Verdict>(`/practice/${p.gameId}/${p.ply}`, { method: 'POST', body: { uci, retry: tried } });
  } catch (e) {
    error.textContent = message(e);
    if (p === puzzle) ask();
    return;
  }
  if (p !== puzzle) return;
  tried = true;
  if (v.correct || !uci) return settled(v, uci, san, fen);

  show(fen, { last: uci, shapes: v.threat ? [arrow(v.threat.uci, 'red')] : [] });
  const draw = (current: number) => coach.replaceChildren(
    headline(`${san} is not the answer`, 'wrong'), h('p', {}, v.note ?? ''),
    v.threat ? ideaView('What happens next', v.threat, 'red', (n) => { showLine(v.threat!, n); draw(n); }, current) : '',
    buttons(button('Try again', ask, true), button('Show the answer', () => answer(''))));
  draw(0);
}

function showLine(idea: Idea, count: number) {
  const last = playOut(idea.fen, idea.san)[count - 1];
  show(last.fen, { last: last.uci });
}

function settled(v: Verdict, uci: string, san: string, fen: string) {
  const p = puzzle!;
  if (uci) show(fen, { last: uci });
  else show(p.fen, { last: p.lastMove, shapes: v.better ? [arrow(v.better.uci, 'green')] : [] });
  const title = !uci ? `The answer is ${v.better?.san[0] ?? 'not known'}` : v.best ? `${san} is the best move` : `${san} works`;
  const draw = (which: string, current: number) => {
    const view = (key: string, label: string, idea: Idea, color: 'red' | 'green') =>
      ideaView(label, idea, color, (n) => { showLine(idea, n); draw(key, n); }, which === key ? current : 0);
    coach.replaceChildren(
      headline(title, uci ? 'right' : ''),
      v.better ? view('better', uci && !v.best ? "The engine's choice" : 'Why it works', v.better, 'green') : '',
      v.played?.threat ? view('played', `Why ${played(p)} was wrong`, { ...v.played.threat, text: `${v.played.note} ${v.played.threat.text}` }, 'red') : '',
      buttons(button('Next position', next, true), h('a', { href: `/game/?id=${p.gameId}&ply=${p.ply}` }, 'See the game')));
  };
  draw('', 0);
}

async function next() {
  const mine = ++request;
  error.textContent = '';
  const query = new URLSearchParams();
  if (filter.value) query.set('theme', filter.value);
  if (puzzle) {
    query.set('skipGame', String(puzzle.gameId));
    query.set('skipPly', String(puzzle.ply));
  }
  try {
    const res = await api<{ counts: Counts; puzzle?: Puzzle }>(`/practice?${query}`);
    if (mine !== request) return;
    const { due, fresh, learned, total } = res.counts;
    $('#counts').textContent = total ? `${due} to repeat, ${fresh} new, ${learned} of ${total} learned` : '';
    $('#layout').hidden = !res.puzzle;
    $('#done').hidden = !!res.puzzle;
    puzzle = res.puzzle;
    tried = false;
    if (puzzle) {
      ground.redrawAll(); // the board may have been hidden until now
      ask();
    } else {
      $('#done-title').textContent = total ? 'You are done for now' : 'Nothing to practice yet';
      $('#done-text').textContent = total
        ? 'Missed positions come back after 10 minutes, solved ones after a day or more. Reviewing more games adds new ones.'
        : 'Positions come from mistakes in reviewed games. Review some games first.';
    }
  } catch (e) {
    if (mine === request) error.textContent = message(e);
  }
}

filter.addEventListener('change', () => {
  history.replaceState(null, '', filter.value ? `?theme=${filter.value}` : location.pathname);
  puzzle = undefined;
  next();
});

const state = await api<State>('/state').catch((e) => { error.textContent = message(e); return undefined; });
if (state && !state.username) location.replace('/games/');
else if (state) next();
