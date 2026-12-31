import type { DrawShape } from '@lichess-org/chessground/draw';
import type { Key } from '@lichess-org/chessground/types';
import { Chess, type Square } from 'chess.js';
import { $, api, causes, dots, formatDate, h, message, type Idea, type State, type Today } from './api';
import { createBoard, destinations, ideaView, play, playOut, squares, stopPlaying } from './board';
import { move as written, words } from './san';

interface Puzzle {
  gameId: number; ply: number; fen: string; lastMove?: string; color: 'white' | 'black'; number: number;
  played: string; takenBack: boolean; opponent: string; endTime: number; streak: number; attempts: number;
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
let today: Today | undefined;

function showToday() {
  if (!today) return;
  const { done, goal, streak } = today;
  $('#today').replaceChildren(dots(today), done >= goal ? 'Done for today!' : `${done} of ${goal}`, streak > 1 ? h('span', { className: 'muted' }, `${streak} days in a row`) : '');
}

function hop() {
  const el = $('#knight');
  el.classList.remove('happy');
  void el.offsetWidth; // restarts the animation
  el.classList.add('happy');
}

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
const headline = (tone: string, ...text: (Node | string)[]) => h('div', { className: 'headline' }, h('span', { className: tone }, ...text));

function ask() {
  stopPlaying();
  const p = puzzle!;
  show(p.fen, { last: p.lastMove, open: true });
  coach.replaceChildren(
    headline('', `You're ${side(p)}. What's a better move than `, written(p.played), '?'),
    h('p', {}, `You ${p.takenBack ? 'nearly ' : ''}played it against ${p.opponent} on ${formatDate(p.endTime)}. Move a piece to answer.`),
    p.attempts ? h('p', { className: 'muted' }, p.streak ? `You've solved this ${p.streak === 1 ? 'once' : `${p.streak} times in a row`}.` : 'This one got you last time.') : '',
    buttons(button('Show the answer', () => answer(''))));
}

async function attempt(from: Key, to: Key) {
  const p = puzzle!;
  const chess = new Chess(p.fen);
  const m = chess.move({ from: from as Square, to: to as Square, promotion: 'q' });
  show(chess.fen(), { last: m.lan });
  coach.replaceChildren(headline('', `Checking ${m.san}…`));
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
  if (!tried && today) {
    today.done++; // the server counted it too
    today.streak ||= 1;
    showToday();
  }
  tried = true;
  if (v.correct || !uci) return settled(v, uci, san, fen);

  show(fen, { last: uci, shapes: v.threat ? [arrow(v.threat.uci, 'red')] : [] });
  const draw = (current: number) => coach.replaceChildren(
    headline('wrong', 'Not quite. ', written(san), ' has a problem'), h('p', {}, ...words(v.note ?? '')),
    v.threat ? ideaView('What happens next', v.threat, 'red', () => play(ground, v.threat!, (n) => showLine(v.threat!, n)), (n) => { showLine(v.threat!, n); draw(n); }, current) : '',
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
  const title = () => (!uci ? ['The answer is ', v.better ? written(v.better.san[0]) : 'not known'] : v.best ? ['Yes! ', written(san), ' is the best move'] : ['Yes, ', written(san), ' works']);
  if (uci) hop();
  const draw = (which: string, current: number) => {
    const view = (key: string, label: string, idea: Idea, color: 'red' | 'green') =>
      ideaView(label, idea, color, () => play(ground, idea, (n) => showLine(idea, n)), (n) => { showLine(idea, n); draw(key, n); }, which === key ? current : 0);
    coach.replaceChildren(
      headline(uci ? 'right' : '', ...title()),
      v.better ? view('better', uci && !v.best ? "The engine's choice" : uci ? 'Why it works' : 'Why it is better', v.better, 'green') : '',
      v.played?.threat ? view('played', `Why ${p.played} went wrong`, { ...v.played.threat, text: `${v.played.note} ${v.played.threat.text}` }, 'red') : '',
      buttons(button(today && today.done >= today.goal ? 'One more' : 'Next puzzle', next, true), h('a', { className: 'button', href: `/game/?id=${p.gameId}&ply=${p.ply}` }, 'See the game')));
  };
  draw('', 0);
}

async function next() {
  stopPlaying();
  const mine = ++request;
  error.textContent = '';
  const query = new URLSearchParams();
  if (filter.value) query.set('theme', filter.value);
  if (puzzle) {
    query.set('skipGame', String(puzzle.gameId));
    query.set('skipPly', String(puzzle.ply));
  }
  try {
    const res = await api<{ counts: Counts; today: Today; puzzle?: Puzzle }>(`/practice?${query}`);
    if (mine !== request) return;
    const { due, fresh, learned, total } = res.counts;
    today = res.today;
    showToday();
    $('#footer').hidden = !total && !filter.value;
    $('#counts').textContent = total ? `${due ? `${due} to repeat, ` : ''}${fresh} new, ${learned} of ${total} learned` : '';
    $('#layout').hidden = !res.puzzle;
    $('#done').hidden = !!res.puzzle;
    puzzle = res.puzzle;
    tried = false;
    if (puzzle) {
      ground.redrawAll(); // the board may have been hidden until now
      ask();
    } else {
      $('#done-title').textContent = total ? "You're all caught up" : 'No puzzles yet';
      $('#done-text').textContent = total
        ? 'Puzzles you missed come back after 10 minutes, solved ones after a day or more.'
        : 'I make them from mistakes in your reviewed games. Come back once a few games are reviewed.';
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
