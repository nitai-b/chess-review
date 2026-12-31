import type { Key, SquareClasses } from '@lichess-org/chessground/types';
import { Chess, type Color, type Square } from 'chess.js';
import { $, api, formatDate, h, message } from './api';
import { createBoard, destinations, squares } from './board';
import { lessons, options, question, sizes, square, whyNot, type Owed, type Question, type Source } from './lessons';
import { move as written, parse, pieces, speak } from './san';

const coach = $('#coach');
const error = $('#error');
const ask = $('#ask');
const size = $<HTMLInputElement>('#size');
const side = $<HTMLSelectElement>('#side');
const coords = $<HTMLInputElement>('#coords');
const ground = createBoard($('#board'), (from, to) => tried(from, to));

// The board itself ignores a touch on an empty square, so that it can scroll the page.
let down: PointerEvent | undefined;
$('#board').addEventListener('pointerdown', (e) => { down = e; });
$('#board').addEventListener('pointerup', (e) => {
  const key = ground.getKeyAtDomPos([e.clientX, e.clientY]);
  if (key && down && e.button === 0 && Math.hypot(e.clientX - down.clientX, e.clientY - down.clientY) < 12) tapped(key);
});

// How the page was left. It may hold anything, so every value is checked.
let lesson = 0;
try {
  const old = JSON.parse(localStorage.getItem('notation') ?? '{}');
  if (lessons[old.lesson]) lesson = old.lesson;
  size.value = sizes[old.size] ? String(old.size) : '0';
  if (['w', 'b', ''].includes(old.side)) side.value = old.side;
  coords.checked = old.coords !== false;
} catch { // storage may be blocked
  size.value = '0';
  coords.checked = true;
}
const remember = () => {
  try { localStorage.setItem('notation', JSON.stringify({ lesson, size: Number(size.value), side: side.value, coords: coords.checked })); } catch {}
};

let games: Source[] = [];
let owed: Owed = {};
let target: Square | undefined; // in the first lesson
let q: Question | undefined; // in the others
let color: Color = 'w';
let misses = 0; // for this question
let settled = true;
let known = 0; // answers right at once in this lesson, only to suggest the next one
let timer: number | undefined;

const headline = (tone: string, ...text: (Node | string)[]) => h('div', { className: 'headline' }, h('span', { className: tone }, ...text));
const button = (label: string, onclick: () => void, primary = false) => h('button', { onclick, className: primary ? 'primary' : '' }, label);
const view = () => (color === 'w' ? 'white' : 'black');

interface Look { fen: string; last?: string; open?: boolean; marks?: SquareClasses; arrow?: string }
function show({ fen, last, open, marks, arrow }: Look) {
  const chess = target ? undefined : new Chess(fen); // an empty board has no kings, so it isn't a position
  const [orig, dest] = arrow ? squares(arrow) : [];
  ground.set({
    fen, orientation: view(), turnColor: chess?.turn() === 'b' ? 'black' : 'white', check: chess?.inCheck() ?? false,
    lastMove: last ? squares(last) : undefined, highlight: { custom: marks ?? new Map() },
    movable: { color: open ? view() : undefined, dests: open && chess ? destinations(chess) : new Map() },
    drawable: { autoShapes: orig ? [{ orig, dest, brush: 'green' }] : [] },
  });
}

/** Counts the first answer to a question. */
async function count(right: boolean, ...items: string[]) {
  try {
    owed = await api<Owed>('/notation', { method: 'POST', body: { items: [...new Set(items)], right } });
    error.textContent = '';
  } catch (e) {
    error.textContent = message(e);
  }
}

// --- asking ---

const intros = [
  'Tap the square I name. Letter first, then number.',
  'I write a move, you play it on the board.',
  'Same again, now with pieces being taken, checks and checkmates.',
  'Castling, pawns that reach the end, and moves where two pieces could go to the same square.',
  'Now the other way round. I play a move, and you pick how to write it.',
];

function next(start = false) {
  clearTimeout(timer);
  color = side.value ? (side.value as Color) : Math.random() < 0.5 ? 'w' : 'b';
  misses = 0;
  settled = false;
  const pieces = sizes[Number(size.value)].pieces;
  if (lesson === 0) {
    const s = square(games, color, pieces, owed, target);
    [q, target] = [undefined, s.target];
    board = s.fen;
    show({ fen: s.fen });
    ask.replaceChildren('Tap ', h('strong', {}, target));
  } else {
    q = question(lesson, games, color, pieces, owed, q);
    [board, target] = [q.fen, undefined];
    if (lesson === 4) return demonstrate(start);
    show({ fen: q.fen, open: true });
    ask.replaceChildren('Play ', h('strong', {}, q.san));
  }
  if (start) coach.replaceChildren(headline('', lessons[lesson].name), h('p', {}, intros[lesson]), help());
  else if (lesson) coach.replaceChildren(h('p', {}, `You're ${color === 'w' ? 'White' : 'Black'}. Which move is ${q!.san}?`), help());
}
let board = ''; // the position asked about

const help = () => h('div', { className: 'buttons' }, button('Show me', reveal));

function choices() {
  return h('div', { className: 'answers' }, ...list.map((san) => h('button', { onclick: () => choose(san), disabled: ruledOut.has(san) }, san)));
}
let list: string[] = [];
let ruledOut = new Set<string>();

/** Plays the move that has to be named. */
function replay() {
  clearTimeout(timer);
  show({ fen: q!.fen });
  timer = window.setTimeout(() => {
    const chess = new Chess(q!.fen);
    chess.move(q!.san);
    show({ fen: chess.fen(), last: q!.uci });
  }, 700);
}

function demonstrate(start: boolean) {
  list = options(q!);
  ruledOut = new Set();
  ask.replaceChildren('How do you write this move?');
  replay();
  coach.replaceChildren(
    start ? h('p', {}, intros[4]) : h('p', {}, `${color === 'w' ? 'White' : 'Black'} just moved.`), choices(),
    h('div', { className: 'buttons' }, button('Play it again', replay), button('Show me', reveal)));
}

// --- answering ---

function done(first: boolean, ...items: string[]) {
  settled = true;
  if (!first) return;
  known++;
  count(true, ...items);
}

/** What comes under a finished question. */
function onward(): (Node | string)[] {
  const more = known >= 10 && lesson < 4;
  if (more) known = 0;
  const go = button(more ? 'Keep going' : 'Next', () => next(), !more);
  const source = q?.source;
  return [
    more ? h('p', {}, `You know these well. Want to try “${lessons[lesson + 1].name}”?`) : '',
    h('div', { className: 'buttons' }, more ? button('Next lesson', () => start(lesson + 1), true) : '', go),
    source?.id ? h('p', { className: 'muted' }, `${q!.full ? '' : 'Some pieces are left out. '}From `, h('a', { href: `/game/?id=${source.id}&ply=${q!.ply}` }, 'your game'), ` against ${source.opponent} on ${formatDate(source.endTime)}.`) : '',
  ];
}

const steps = ['no', 'one', 'two', 'three', 'four', 'five', 'six', 'seven'];

/** The way from one square to another, as the player sees the board. */
function way(from: string, to: string): string {
  const turn = color === 'w' ? 1 : -1;
  const x = (to.charCodeAt(0) - from.charCodeAt(0)) * turn;
  const y = (Number(to[1]) - Number(from[1])) * turn;
  const part = (n: number, plus: string, minus: string) => (n ? `${steps[Math.abs(n)]} ${n > 0 ? plus : minus}` : '');
  return [part(y, 'up', 'down'), part(x, 'to the right', 'to the left')].filter(Boolean).join(' and ');
}

/** The column and the row of a square, which cross on it. */
function cross(s: string): SquareClasses {
  const marks: SquareClasses = new Map();
  for (let i = 0; i < 8; i++) {
    marks.set(`${s[0]}${i + 1}` as Key, 'hint');
    marks.set(`${'abcdefgh'[i]}${s[1]}` as Key, 'hint');
  }
  return marks;
}

function tapped(key: Key) {
  if (!target || settled) return;
  const want = target;
  if (key === want) {
    done(!misses, want);
    show({ fen: board, marks: new Map([[want, 'hit']]) });
    const slow = misses > 0 || known >= 10;
    coach.replaceChildren(headline('right', `Yes, that's ${want}.`), ...(slow ? onward() : []));
    if (!slow) timer = window.setTimeout(next, 900);
    return;
  }
  if (!misses++) count(false, want, key);
  const mirrored = color === 'b' && key.charCodeAt(0) + want.charCodeAt(0) === 201 && Number(key[1]) + Number(want[1]) === 9;
  const swapped = key.charCodeAt(0) - 96 === Number(want[1]) && want.charCodeAt(0) - 96 === Number(key[1]);
  show({ fen: board, marks: misses > 1 ? cross(want).set(key, 'miss') : new Map([[key, 'miss']]) });
  coach.replaceChildren(
    headline('wrong', `That's ${key}.`),
    h('p', {}, mirrored ? "You're looking from Black's side now, so the letters run the other way and 8 is closest to you."
      : swapped ? `Letter first: ${want} is column ${want[0]}, row ${want[1]}.` : `${want} is ${way(key, want)} from there.`),
    misses > 1 ? h('p', {}, `The lit column is ${want[0]} and the lit row is ${want[1]}. They cross on ${want}.`) : '', help());
}

function tried(from: Key, to: Key) {
  if (!q || settled) return;
  const promotes = new Chess(q.fen).moves({ square: from as Square, verbose: true }).some((m) => m.to === to && m.promotion);
  if (promotes && q.uci.startsWith(from + to)) return promote();
  play(from, to, 'q');
}

/** Asks what the pawn becomes. */
function promote() {
  coach.replaceChildren(h('p', {}, 'And what does the pawn become?'),
    h('div', { className: 'answers' }, ...['Q', 'R', 'B', 'N'].map((p) => button(pieces[p], () => play(q!.uci.slice(0, 2), q!.uci.slice(2, 4), p.toLowerCase())))));
}

function play(from: string, to: string, promotion: string) {
  const chess = new Chess(q!.fen);
  const m = chess.move({ from, to, promotion });
  if (m.lan === q!.uci) {
    done(!misses, q!.kind, m.to);
    show({ fen: chess.fen(), last: m.lan });
    const quick = lesson === 1 && !misses && known < 10;
    coach.replaceChildren(headline('right', 'Yes, ', written(q!.san), '!'), h('p', {}, `${speak(q!.san)}.`), ...(quick ? [] : onward()));
    if (quick) timer = window.setTimeout(next, 1400);
    else focusNext();
    return;
  }
  if (!misses++) count(false, q!.kind, ...(m.to === q!.uci.slice(2, 4) ? [] : [q!.uci.slice(2, 4)]));
  show({ fen: q!.fen, open: true });
  coach.replaceChildren(headline('wrong', 'That would be ', written(m.san), '.'), h('p', {}, hint(m.piece.toUpperCase(), from, m.to)), help());
}

/** What to look at after a wrong move. */
function hint(piece: string, from: string, to: string): string {
  const p = parse(q!.san);
  if (!p) return `This is castling. Move the king two squares ${q!.san === 'O-O' ? 'towards the nearer rook' : 'towards the farther rook'}, and the rook comes along.`;
  const mine = pieces[piece] ?? 'pawn';
  const want = p.piece || 'P';
  if (piece !== want) return p.piece ? `You moved the ${mine}. ${p.piece} stands for the ${pieces[p.piece]}.` : `You moved the ${mine}. There is no capital letter in front, so this is a pawn move.`;
  if (to !== p.to) return `The ${mine} is right, but it has to land on ${p.to}. That's ${way(to, p.to)} from ${to}.`;
  if (from === q!.uci.slice(0, 2)) return `The pawn is right, but =${p.becomes} means it becomes a ${pieces[p.becomes]}.`;
  const which = p.file && p.rank ? `the one on ${p.file}${p.rank}` : p.file ? `the one from the ${p.file}-file` : `the one from row ${p.rank}`;
  return `Right square, but the wrong ${mine}. The ${p.file}${p.rank}${p.piece ? ` after the ${p.piece}` : ' in front'} means ${which}.`;
}

function choose(san: string) {
  if (!q || settled) return;
  if (san === q.san) {
    done(!misses, q.kind, q.uci.slice(2, 4));
    clearTimeout(timer);
    const chess = new Chess(q.fen);
    chess.move(q.san);
    show({ fen: chess.fen(), last: q.uci });
    ask.replaceChildren(h('strong', {}, q.san));
    coach.replaceChildren(headline('right', 'Yes, ', written(q.san), '!'), h('p', {}, `${speak(q.san)}.`), ...onward());
    return focusNext();
  }
  if (!misses++) count(false, q.kind);
  ruledOut.add(san);
  coach.replaceChildren(headline('wrong', `Not ${san}.`), h('p', {}, whyNot(q, san)), choices(),
    h('div', { className: 'buttons' }, button('Play it again', replay), button('Show me', reveal)));
}

/** Gives the answer. It counts as a miss, so it comes back. */
function reveal() {
  if (settled) return;
  clearTimeout(timer);
  settled = true;
  if (target) {
    if (!misses) count(false, target);
    show({ fen: board, marks: cross(target).set(target, 'hit') });
    coach.replaceChildren(headline('', `${target} is here.`), h('p', {}, `Column ${target[0]} and row ${target[1]} cross on it.`), ...onward());
  } else {
    if (!misses) count(false, q!.kind);
    show({ fen: q!.fen, arrow: q!.uci });
    ask.replaceChildren(h('strong', {}, q!.san));
    coach.replaceChildren(headline('', 'This is ', written(q!.san), '.'), h('p', {}, `${speak(q!.san)}.`), ...onward());
  }
  focusNext();
}

/** So Enter goes on. */
const focusNext = () => coach.querySelector<HTMLElement>('.buttons .primary')?.focus({ preventScroll: true });

// --- the page around it ---

function start(which = lesson) {
  lesson = which;
  known = 0;
  remember();
  $('#lessons').replaceChildren(...lessons.map((l, i) => {
    const b = h('button', { onclick: () => start(i) }, `${i + 1}`, h('span', {}, `. ${l.name}`));
    b.setAttribute('aria-label', `${i + 1}. ${l.name}`);
    b.setAttribute('aria-pressed', String(i === lesson));
    return b;
  }));
  for (const el of document.querySelectorAll<HTMLElement>('[data-from]')) el.hidden = Number(el.dataset.from) > lesson;
  settings();
  next(true);
}

function settings() {
  const at = Number(size.value);
  $('#size-name').textContent = !lesson && !at ? 'Empty' : sizes[at].name;
  size.setAttribute('aria-valuetext', $('#size-name').textContent!);
  $('#size-note').textContent = at === 4 ? 'The start of a game, or one where nothing has been taken yet.'
    : at ? 'Turn it up as you get used to it. Real games start with every piece on.' : 'Turn it up to get used to a real board.';
  $('.play').classList.toggle('no-coords', !coords.checked);
}

size.addEventListener('input', () => { remember(); settings(); next(true); });
side.addEventListener('change', () => { remember(); next(true); });
coords.addEventListener('change', () => { remember(); settings(); });

try {
  ({ games, owed } = await api<{ games: Source[]; owed: Owed }>('/notation'));
} catch (e) {
  error.textContent = message(e); // the lessons have a few games of their own
}
start();
