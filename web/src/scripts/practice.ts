import type { DrawShape } from '@lichess-org/chessground/draw';
import type { Key } from '@lichess-org/chessground/types';
import { Chess, type Square } from 'chess.js';
import { $, api, causes, dots, formatDate, h, message, type Idea, type State, type Today } from './api';
import { createBoard, destinations, playOut, squares, stopPlaying } from './board';
import { button, buttons, headline, link, say, showMe } from './coach';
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

const filter = $<HTMLSelectElement>('#theme-filter');
const error = $('#error');
const ground = createBoard($('#board'), (from, to) => attempt(from, to));

interface Others { moves: Idea[]; more: boolean }

let puzzle: Puzzle | undefined;
let others: Promise<Others | undefined> | undefined; // what else would count, once the puzzle is settled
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

/** Asks the question, or asks for yet another answer. */
function ask(another = false) {
  stopPlaying();
  scrollTo(0, 0);
  const p = puzzle!;
  show(p.fen, { last: p.lastMove, open: true });
  say(false,
    headline('', `You're ${side(p)}. What ${another ? 'else ' : ''}beats `, written(p.played), '?'),
    h('p', {}, `You ${p.takenBack ? 'nearly ' : ''}played it against ${p.opponent} on ${formatDate(p.endTime)}. Move a piece to answer.`),
    p.attempts ? h('p', { className: 'muted' }, p.streak ? `You've solved this ${p.streak === 1 ? 'once' : `${p.streak} times in a row`}.` : 'This one got you last time.') : '',
    buttons(button('See answer', () => answer(''))));
}

async function attempt(from: Key, to: Key) {
  const p = puzzle!;
  const chess = new Chess(p.fen);
  const m = chess.move({ from: from as Square, to: to as Square, promotion: 'q' });
  show(chess.fen(), { last: m.lan });
  say(false, headline('', `Checking ${m.san}…`));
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
  say(true,
    headline('wrong', 'Not quite. ', written(san), ' has a problem'),
    h('p', {}, ...words([v.note, v.threat?.text].filter(Boolean).join(' '))),
    buttons(button('Try again', () => ask(), true), v.threat ? showMe(ground, v.threat, (n) => showLine(v.threat!, n)) : '', button('See answer', () => answer(''))));
}

function showLine(idea: Idea, count: number) {
  const last = playOut(idea.fen, idea.san)[count - 1];
  show(last.fen, { last: last.uci });
}

/** What to show about a solved puzzle: why the answer is good, why your move was not, or another good move. */
type View = 'answer' | 'mistake' | number;

function settled(v: Verdict, uci: string, san: string, fen: string) {
  const p = puzzle!;
  const { better } = v;
  const threat = v.played?.threat;
  let more: Others | undefined;
  let failed = false;
  let view: View = better ? 'answer' : 'mistake';
  if (uci) hop();

  const answerBoard = () => (uci ? show(fen, { last: uci }) : show(p.fen, { last: p.lastMove, shapes: better ? [arrow(better.uci, 'green')] : [] }));
  const open = (to: View) => {
    stopPlaying();
    view = to;
    if (to === 'answer') answerBoard();
    else if (to === 'mistake') show(threat!.fen, { shapes: [arrow(threat!.uci, 'red')] });
    else show(p.fen, { last: p.lastMove, shapes: [arrow(more!.moves[to].uci, 'green')] });
    draw();
  };
  const waiting = h('span', { className: 'muted' }, 'Looking for other good moves…');
  const otherMoves = () => {
    if (failed) return '';
    if (!more) return waiting;
    const n = more.moves.length;
    return n ? link(`Also good (${n}${more.more ? '+' : ''})`, () => open(0)) : h('span', { className: 'muted' }, 'No other move is as good.');
  };
  const draw = () => {
    const idea = view === 'answer' ? better : view === 'mistake' ? threat : more!.moves[view];
    const title = view === 'mistake' && better ? headline('wrong', 'Why not ', written(p.played), '?')
      : typeof view === 'number' ? headline('right', 'Other good moves')
      : !uci ? headline('', 'The answer is ', better ? written(better.san[0]) : 'not known')
      : v.best ? headline('right', 'Yes! ', written(san), ' is the best move') : headline('right', 'Yes, ', written(san), ' works');
    const text = !idea ? '' : view === 'mistake' ? `${v.played!.note} ${idea.text}` : view === 'answer' && uci && !v.best ? `The engine's choice: ${idea.text}` : idea.text;
    say(true, title,
      typeof view === 'number' ? h('div', { className: 'choices' }, ...more!.moves.map((m, i) => {
        const b = button(m.san[0], () => open(i));
        b.setAttribute('aria-pressed', String(i === view));
        return b;
      })) : '',
      text ? h('p', {}, ...words(text)) : '',
      typeof view === 'number' ? h('p', {}, link('Back', () => open(better ? 'answer' : 'mistake'))) : h('div', { className: 'links' },
        view !== 'answer' && better ? link(`Why ${better.san[0]}?`, () => open('answer')) : '',
        view !== 'mistake' && threat ? link(`Why not ${p.played}?`, () => open('mistake')) : '',
        otherMoves(),
        h('a', { href: `/game/?id=${p.gameId}&ply=${p.ply}` }, 'See game')),
      buttons(button(today && today.done >= today.goal ? 'One more' : 'Next puzzle', next, true), button('Try another', () => ask(true)),
        idea ? showMe(ground, idea, (n) => showLine(idea, n)) : ''));
  };
  answerBoard();
  draw();

  others ??= api<Others>(`/practice/${p.gameId}/${p.ply}/others`).catch(() => undefined);
  others.then((found) => {
    if (found) more = { ...found, moves: found.moves.filter((m) => m.uci !== uci) };
    else failed = true;
    waiting.replaceWith(otherMoves()); // does nothing once something else is said
  });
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
    others = undefined;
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
