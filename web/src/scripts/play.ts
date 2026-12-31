import type { DrawShape } from '@lichess-org/chessground/draw';
import type { Key } from '@lichess-org/chessground/types';
import { Chess, type Square } from 'chess.js';
import { $, api, formatReason, h, message, type Idea, type State } from './api';
import { createBoard, destinations, ideaView, play, playOut, squares, stopPlaying } from './board';
import { move as written, words } from './san';

interface Tally { moves: number; blunders: number; fixed: number }
interface Match {
  id: number; color: 'white' | 'black'; level: number; warnings: number; left: number; moves: string[];
  outcome: '' | '1-0' | '0-1' | '1/2-1/2'; reason: string; gameId?: number; tally: Tally; earlier?: Tally & { games: number };
}
interface Warning { san: string; note: string; threat?: Idea }
interface Answer { match?: Match; warning?: Warning }

const coach = $('#coach');
const error = $('#error');
const setup = $<HTMLFormElement>('#setup');
const resign = $<HTMLButtonElement>('#resign');
const ground = createBoard($('#board'), (from, to) => move(from, to));

let levels: { name: string; about: string }[] = [];
let match: Match | undefined;
let chess = new Chess(); // the match as far as it was played
let busy = false; // waiting for the server

const pause = (ms: number) => new Promise((r) => setTimeout(r, ms));
const headline = (tone: string, ...text: (Node | string)[]) => h('div', { className: 'headline' }, h('span', { className: tone }, ...text));
const button = (label: string, onclick: () => void, primary = false) => h('button', { onclick, className: primary ? 'primary' : '' }, label);
const buttons = (...all: (Node | '')[]) => h('div', { className: 'buttons' }, ...all);
const times = (n: number) => (n === 1 ? 'once' : `${n} times`);

/** Puts a position on the board. The pieces only move when it is your turn. */
function show(at: Chess, last?: string, options: { open?: boolean; shapes?: DrawShape[] } = {}) {
  const turn = at.turn() === 'w' ? 'white' : 'black';
  ground.set({
    fen: at.fen(), orientation: match!.color, turnColor: turn, check: at.inCheck(), lastMove: last ? squares(last) : undefined,
    movable: { color: options.open ? turn : undefined, dests: options.open ? destinations(at) : new Map() },
    drawable: { autoShapes: options.shapes ?? [] },
  });
}

/** Plays out the match's moves and shows where it stands. */
function load(m: Match) {
  match = m;
  chess = new Chess();
  for (const uci of m.moves) chess.move({ from: uci.slice(0, 2), to: uci.slice(2, 4), promotion: uci[4] });
  setup.hidden = true;
  const layout = $('#layout');
  if (layout.hidden) {
    layout.hidden = false;
    ground.redrawAll(); // it could not be measured while hidden
  }
  $('#against').textContent = `Stockfish, ${levels[m.level].name.toLowerCase()} level. No clock, so take your time.`;
  resign.hidden = !!m.outcome;
  stopPlaying();
  show(chess, m.moves.at(-1), { open: !m.outcome });
  showMoves();
  if (m.outcome) finished(m);
  else yourTurn(m);
}

function showMoves() {
  const san = chess.history();
  const box = $('#moves');
  box.hidden = !san.length;
  box.replaceChildren(...Array.from({ length: Math.ceil(san.length / 2) }, (_, i) =>
    h('div', { className: 'pair' }, h('span', { className: 'muted' }, `${i + 1}.`), ...san.slice(2 * i, 2 * i + 2).map((s) => h('span', {}, written(s))))));
  box.scrollTop = box.scrollHeight;
}

function yourTurn(m: Match) {
  const last = m.moves.length ? chess.history().at(-1) : '';
  const warnings = m.warnings < 0 ? '' : !m.warnings ? '' : m.left ? `${m.left} ${m.left === 1 ? 'warning' : 'warnings'} left.` : 'No warnings left. You can do this!';
  coach.replaceChildren(
    last ? headline('', 'I played ', written(last), '. Your move.') : headline('', 'You start. Good luck!'),
    chess.inCheck() ? h('p', {}, "You're in check.") : '',
    m.moves.length < 2 ? h('p', { className: 'muted' }, "Before each move, ask what your opponent wants to do next, and whether your piece is safe where it lands.") : '',
    warnings ? h('p', { className: 'muted' }, warnings) : '');
}

async function move(from: Key, to: Key) {
  if (!match || busy) return;
  const next = new Chess(chess.fen());
  const m = next.move({ from: from as Square, to: to as Square, promotion: 'q' });
  show(next, m.lan);
  coach.replaceChildren(headline('', 'Let me think…'));
  await send(m.lan, next, false);
}

async function send(uci: string, after: Chess, anyway: boolean) {
  const mine = match!;
  busy = true;
  resign.disabled = true;
  error.textContent = '';
  try {
    // The computer is quick. A short wait makes it easier to see its move.
    const [res] = await Promise.all([
      api<Answer>(`/play/${mine.id}/move`, { method: 'POST', body: { uci, ply: mine.moves.length, anyway } }), pause(500)]);
    if (res.warning) {
      match = res.match!;
      warn(uci, after, res.warning);
    } else load(res.match!);
  } catch (e) {
    await recover(e);
  }
  busy = false;
  resign.disabled = false;
}

/** After a failure, the server knows best how far the game got. */
async function recover(e: unknown) {
  try {
    await open();
  } catch {
    if (match) load(match);
  }
  error.textContent = message(e);
}

function warn(uci: string, after: Chess, w: Warning, why = false) {
  stopPlaying();
  show(after, uci, { shapes: why && w.threat ? [{ orig: squares(w.threat.uci)[0], dest: squares(w.threat.uci)[1], brush: 'red' }] : [] });
  const line = (n: number) => {
    const at = playOut(w.threat!.fen, w.threat!.san)[n - 1];
    show(new Chess(at.fen), at.uci);
  };
  const left = match!.left;
  coach.replaceChildren(
    headline('wrong', 'Careful, ', written(w.san), ' has a problem'),
    why ? h('p', {}, ...words(w.note)) : h('p', {}, 'Take another look before you play it.'),
    why && w.threat ? ideaView('What happens next', w.threat, 'red', () => play(ground, w.threat!, line), line) : '',
    buttons(
      button('Take it back', () => load(match!), true),
      button('Play it anyway', () => {
        if (busy) return;
        stopPlaying();
        show(after, uci);
        coach.replaceChildren(headline('', 'Let me think…'));
        send(uci, after, true);
      }),
      why ? '' : button("What's wrong with it?", () => warn(uci, after, w, true))),
    match!.warnings > 0 ? h('p', { className: 'muted' }, left ? `${left} ${left === 1 ? 'warning' : 'warnings'} left after this one.` : 'That was your last warning.') : '');
}

function finished(m: Match) {
  const won = m.outcome === (m.color === 'white' ? '1-0' : '0-1');
  const title = m.outcome === '1/2-1/2' ? 'A draw' : won ? 'You won' : m.reason === 'resigned' ? 'You resigned' : 'I won this one';
  const { moves, blunders, fixed } = m.tally;
  const kept = blunders - fixed;
  const story = !blunders ? `Not one blunder in ${moves} ${moves === 1 ? 'move' : 'moves'}.${moves >= 10 ? ' Well done!' : ''}`
    : `In ${moves} moves you went for a blunder ${times(blunders)}. ${!kept ? (fixed === 1 ? 'You took it back.' : 'You took them all back.')
      : fixed ? `You took back ${fixed} and played ${kept}.` : m.warnings ? '' : 'Try the next one with warnings on.'}`;
  const e = m.earlier;
  const rate = (t: Tally) => (t.moves ? (10 * t.blunders) / t.moves : 0);
  const enough = e && e.games >= 3 && moves >= 10;
  coach.replaceChildren(
    headline(won ? 'right' : '', m.reason === 'resigned' ? title : `${title} by ${formatReason(m.reason)}${won ? '!' : ''}`),
    h('p', {}, story),
    enough ? h('p', { className: 'muted' }, `That's ${rate(m.tally).toFixed(1)} for every 10 moves. In your last ${e.games} games it was ${rate(e).toFixed(1)}.`) : '',
    h('p', { className: 'muted' }, blunders ? "I'm reviewing the game now. Your blunders become practice puzzles, also the ones you took back." : "I'm reviewing the game now."),
    buttons(h('a', { className: 'button primary', href: `/game/?id=${m.gameId}` }, 'Walk me through it'), button('Play again', () => choose(m))));
  if (won) $('#knight').classList.add('happy');
}

/** Shows the form for a new game, set to what was played last. */
function choose(last?: Match) {
  $('#layout').hidden = true;
  $('#against').textContent = 'A full game against Stockfish, at a level that suits you.';
  $('#levels').replaceChildren(...levels.map((l, i) => h('label', {},
    h('input', { type: 'radio', name: 'level', value: String(i), checked: i === (last?.level ?? 1) }),
    h('span', {}, h('strong', {}, l.name), h('small', {}, l.about)))));
  if (last) for (const el of setup.querySelectorAll<HTMLInputElement>('[name=warnings]')) el.checked = el.value === String(last.warnings);
  setup.hidden = false;
}

async function open() {
  const res = await api<{ match?: Match; levels: typeof levels }>('/play');
  levels = res.levels;
  if (res.match && (!res.match.outcome || res.match.id === match?.id)) load(res.match);
  else choose(res.match);
}

setup.addEventListener('submit', async (e) => {
  e.preventDefault();
  const go = setup.querySelector('button')!;
  const form = new FormData(setup);
  go.disabled = true;
  error.textContent = '';
  $('#knight').classList.remove('happy');
  try {
    load((await api<Answer>('/play', {
      method: 'POST', body: { color: form.get('color'), level: Number(form.get('level')), warnings: Number(form.get('warnings')) },
    })).match!);
    scrollTo(0, 0);
  } catch (err) {
    await recover(err);
  }
  go.disabled = false;
});

resign.addEventListener('click', async () => {
  if (!match || busy || !confirm('Resign this game?')) return;
  busy = true;
  error.textContent = '';
  try {
    const res = await api<Answer>(`/play/${match.id}/resign`, { method: 'POST' });
    if (res.match) load(res.match);
    else choose(match);
  } catch (e) {
    await recover(e);
  }
  busy = false;
});

const state = await api<State>('/state').catch((e) => { error.textContent = message(e); return undefined; });
if (state && !state.username) location.replace('/games/');
else if (state?.engineError) error.textContent = state.engineError;
else if (state) await open().catch((e) => { error.textContent = message(e); });
