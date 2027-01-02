import type { DrawShape } from '@lichess-org/chessground/draw';
import type { Key } from '@lichess-org/chessground/types';
import { Chess, type Square } from 'chess.js';
import {
  $, api, classes, formatDate, formatReason, formatScore, formatTimeControl, h, isUser, mark, message, standing,
  type Class, type Game, type Idea, type Line, type Move, type Position, type Review, type State,
} from './api';
import { createBoard, destinations, ideaView, moveShapes, play, playOut, squares, stopPlaying, type Step } from './board';
import { createChat } from './chat';
import { createGraph } from './graph';
import { move as written, speak, words } from './san';

const slips: Class[] = ['inaccuracy', 'mistake', 'miss', 'blunder'];
const quiet: Class[] = ['best', 'excellent', 'good', 'book', 'forced']; // no mark in the move list
const params = new URLSearchParams(location.search);
const id = Number(params.get('id'));

let game: Game;
let username = '';
let you: Move['color'] | undefined; // undefined when it is someone else's game
let moments: number[] = []; // the plies worth a look, in order
let wrapped = false; // the walk-through is at its closing words
let walking: number | undefined; // the timer that plays the game on to the next moment
const pace = 700; // milliseconds per move, slow enough to follow

// Finding a better move than the one played at `ply`. The board then shows the position before it.
interface Verdict { correct: boolean; best: boolean; note?: string; threat?: Idea }
interface Fix { ply: number; hints: number; tried?: Step; verdict?: Verdict; error?: string }
let fixing: Fix | undefined;
const settled = new Map<number, 'fixed' | 'seen'>(); // mistakes whose answer may be shown, by ply
let review: Review | undefined;
let fens: string[] = [];
let steps: Step[] = [];
let ply = 0;
let orientation: 'white' | 'black' = 'white';
let moveGraph: ((ply: number) => void) | undefined;

// Moves the user tries out, branching off the game at `ply`.
let branch: Step[] = [];
let branchAt = 0; // how many of them are on the board
let branchLines: Line[] | undefined;
let branchError = '';
let branchText = ''; // what an explained line shows
let home = 0; // where "Back to the game" returns to
let asking: AbortController | undefined;

const ground = createBoard($('#board'), (from, to) => tryMove(from, to));

const currentFen = () => (fixing?.tried ? fixing.tried.fen : branchAt ? branch[branchAt - 1].fen : fens[ply]);

function load(g: Game) {
  game = g;
  review = g.review;
  if (review) {
    fens = review.positions.map((p) => p.fen);
    steps = review.moves.map((m, i) => ({ san: m.san, uci: m.uci, fen: fens[i + 1] }));
  } else {
    const chess = new Chess();
    chess.loadPgn(g.pgn ?? '');
    const history = chess.history({ verbose: true });
    steps = history.map((m) => ({ san: m.san, uci: m.lan, fen: m.after }));
    fens = [history[0]?.before ?? chess.fen(), ...steps.map((s) => s.fen)];
  }
}

// --- moving around ---

function go(to: number) {
  halt();
  wrapped = false;
  leaveBranch();
  ply = Math.max(0, Math.min(fens.length - 1, to));
  render();
}

/** Stops whatever moves the pieces by itself. */
function halt() {
  stopPlaying();
  clearTimeout(walking);
  walking = undefined;
}

function leaveBranch() {
  asking?.abort();
  fixing = undefined;
  branch = [];
  branchAt = 0;
  branchLines = undefined;
  branchError = '';
  branchText = '';
}

function step(by: 1 | -1) {
  halt();
  if (!branch.length) return go(ply + by);
  if (by < 0 && branchAt <= 1) return go(home);
  const next = Math.min(branch.length, branchAt + by);
  if (next === branchAt) return;
  branchAt = next;
  showBranch();
}

function tryMove(from: Key, to: Key) {
  halt();
  if (fixing) return attempt(from, to);
  const chess = new Chess(currentFen());
  const m = chess.move({ from: from as Square, to: to as Square, promotion: 'q' });
  const known = branch[branchAt];
  if (!branchAt && steps[ply]?.uci === m.lan) return go(ply + 1); // that was the game move
  if (!branchAt) home = ply;
  if (known?.uci !== m.lan) branchText = '';
  if (known?.uci !== m.lan) branch = [...branch.slice(0, branchAt), { san: m.san, uci: m.lan, fen: chess.fen() }];
  branchAt++;
  showBranch();
}

/** Puts the first `count` moves of an engine line on the board. */
function playLine(line: Line, count: number) {
  halt();
  if (!branchAt) home = ply;
  branchText = '';
  branch = [...branch.slice(0, branchAt), ...playOut(currentFen(), line.san)];
  branchAt += count;
  showBranch();
}

/** Shows an explained line, which starts at position `from`. */
function showIdea(idea: Idea, from: number, count: number) {
  const back = branchAt ? home : ply;
  leaveBranch();
  home = back;
  ply = from;
  branch = playOut(idea.fen, idea.san);
  branchAt = count;
  branchText = idea.text;
  showBranch();
}

async function showBranch() {
  asking?.abort();
  const mine = (asking = new AbortController());
  branchLines = undefined;
  branchError = '';
  render();
  try {
    const res = await api<{ lines: Line[] }>('/eval', { method: 'POST', body: { fen: currentFen() }, signal: mine.signal });
    if (mine.signal.aborted) return;
    branchLines = res.lines;
  } catch (e) {
    if (mine.signal.aborted) return;
    branchError = message(e);
  }
  render();
}

/** The moves to walk through: what cost the player most, and their best finds. */
function pickMoments(r: Review): number[] {
  const mine = r.moves.map((m, i) => ({ ...m, ply: i + 1 })).filter((m) => !you || m.color === you);
  const of = (...which: Class[]) => mine.filter((m) => which.includes(m.class));
  const costly = of('mistake', 'miss', 'blunder').sort((a, b) => b.loss - a.loss).slice(0, 6);
  // What went well: special moves first, then good ones the coach can say more about, and a mate in any case.
  const mate = mine.filter((m) => m.san.endsWith('#'));
  const special = of('brilliant', 'great').slice(0, 2);
  const solid = of('best').filter((m) => !m.san.endsWith('#') && /\. ./.test(m.note)).slice(0, Math.max(0, 2 - special.length));
  const fine = [...special, ...solid, ...mate.filter((m) => !special.includes(m))];
  const all = [...(costly.length ? costly : of('inaccuracy').slice(0, 3)), ...fine];
  return all.map((m) => m.ply).sort((a, b) => a - b);
}

/** Where the walk-through is, whatever the board shows. */
const here = () => (fixing ? fixing.ply : branch.length ? home : ply);

/** Plays the game on to the next moment, or to its end. */
function walk() {
  const again = wrapped;
  const from = again ? 0 : here();
  const replay = !!fixing; // the move that was fixed is still to be played
  go(from);
  const last = fens.length - 1;
  if (from === last) {
    wrapped = true;
    return render();
  }
  const target = moments.find((p) => p > from) ?? last;
  const tick = () => {
    ply++;
    walking = ply < target ? window.setTimeout(tick, pace) : undefined;
    render();
  };
  walking = window.setTimeout(tick, replay || again ? pace : 150);
  render();
}

/** The one big button: what it does depends on where you are. */
function guide(): { label: string; act: () => void } {
  if (walking) return { label: 'Pause', act: () => { halt(); render(); } };
  if (fixing) {
    if (fixing.tried && !fixing.verdict) return { label: 'Checking…', act: () => {} };
    if (fixing.verdict?.correct) return { label: 'Next highlight', act: walk };
    if (fixing.verdict) return { label: 'Try again', act: () => fix(fixing!.ply, fixing!.hints) };
    return { label: 'Hint', act: () => { fixing!.hints = Math.min(2, fixing!.hints + 1); render(); } };
  }
  if (!branchAt && open(ply)) return { label: 'Fix move', act: () => fix(ply) };
  const at = here();
  if (wrapped) return { label: 'Start over', act: walk };
  if (at === fens.length - 1) return { label: 'Finish', act: walk };
  return { label: moments.some((p) => p > at) ? (at ? 'Next highlight' : 'Start') : 'Play to the end', act: walk };
}

// --- fixing a mistake ---

/** Whether the move at a ply is the player's mistake with its answer still hidden. */
function open(at: number): boolean {
  const m = review?.moves[at - 1];
  return !!m && m.color === you && !settled.has(at) && ['mistake', 'miss', 'blunder'].includes(m.class) && !!review!.positions[at - 1].lines.length;
}

function fix(at: number, hints = 0) {
  go(at - 1);
  fixing = { ply: at, hints };
  render();
}

function reveal(at: number) {
  settled.set(at, 'seen');
  go(at);
}

async function attempt(from: Key, to: Key) {
  const mine = fixing!;
  const chess = new Chess(fens[mine.ply - 1]);
  const m = chess.move({ from: from as Square, to: to as Square, promotion: 'q' });
  mine.tried = { san: m.san, uci: m.lan, fen: chess.fen() };
  mine.error = undefined;
  render();
  try {
    // A retry, so that it does not count as practice: the move is fresh in mind.
    const verdict = await api<Verdict>(`/practice/${id}/${mine.ply}`, { method: 'POST', body: { uci: m.lan, retry: true } });
    if (mine !== fixing) return;
    mine.verdict = verdict;
    if (verdict.correct) settled.set(mine.ply, 'fixed');
  } catch (e) {
    if (mine !== fixing) return;
    mine.tried = undefined;
    mine.error = message(e);
  }
  render();
}

/** What the board points at while fixing. */
function fixShapes(f: Fix): DrawShape[] {
  const [orig, dest] = squares(review!.positions[f.ply - 1].lines[0].uci);
  if (!f.tried) return f.hints > 1 ? [{ orig, dest, brush: 'yellow' }] : f.hints ? [{ orig, brush: 'yellow' }] : [];
  const { verdict, tried } = f;
  if (!verdict) return [];
  const at = squares(tried.uci)[1];
  if (verdict.correct) return [{ orig: at, label: { text: '✓', fill: '#35803f' } }];
  const bad: DrawShape = { orig: at, label: { text: '✕', fill: '#b3261e' } };
  if (!verdict.threat) return [bad];
  const [a, b] = squares(verdict.threat.uci);
  return [{ orig: a, dest: b, brush: 'red' }, bad];
}

function nextOf(c: Class, color: Move['color']) {
  if (!review) return;
  const n = review.moves.length;
  for (let k = 0; k < n; k++) {
    const i = (ply + k) % n;
    if (review.moves[i].class === c && review.moves[i].color === color) return go(i + 1);
  }
}

// --- drawing ---

function render() {
  const fen = currentFen();
  const chess = new Chess(fen);
  const turn = chess.turn() === 'w' ? 'white' : 'black';
  const last = fixing?.tried ?? (branchAt ? branch[branchAt - 1] : steps[ply - 1]);

  const move = branchAt || fixing ? undefined : review?.moves[ply - 1];
  // An arrow to the better move would give the answer away.
  const shapes = fixing ? fixShapes(fixing) : move && !walking ? moveShapes(open(ply) ? { ...move, better: undefined } : move) : [];
  const still = !!fixing?.tried;
  ground.set({
    fen, orientation, turnColor: turn, check: chess.inCheck(),
    lastMove: last ? squares(last.uci) : undefined,
    movable: { color: still ? undefined : turn, dests: still ? new Map() : destinations(chess) },
    drawable: { autoShapes: shapes },
  });

  renderEval(chess);
  renderPlayers();
  renderCoach(move, chess);
  renderGuide();
  renderTrack();
  chat?.suggest(!walking && move && move.color === (you ?? move.color) ? move : undefined);
  renderLines();
  renderMoves();
  moveGraph?.(ply);
  const atEnd = branchAt ? branchAt === branch.length : ply === fens.length - 1;
  $<HTMLButtonElement>('#forward').disabled = atEnd;
  $<HTMLButtonElement>('#previous').disabled = !branchAt && ply === 0;
}

/** White's score and win chance for what is on the board, once known. */
function evaluation(chess: Chess): Pick<Position, 'score' | 'win'> | undefined {
  if (!branchAt) return review?.positions[ply];
  if (chess.isCheckmate()) return { score: { cp: 0, mate: 0 }, win: chess.turn() === 'w' ? 0 : 1 };
  if (chess.isStalemate() || chess.isInsufficientMaterial()) return { score: { cp: 0 }, win: 0.5 };
  const score = branchLines?.[0]?.score;
  if (!score) return undefined;
  const win = score.mate !== undefined ? (score.mate > 0 ? 1 : 0) : 1 / (1 + Math.exp(-0.00368208 * score.cp));
  return { score, win };
}

function renderEval(chess: Chess) {
  const bar = $('#evalbar');
  bar.style.visibility = review || branchAt ? 'visible' : 'hidden';
  const e = evaluation(chess);
  if (!e) return; // keep the old value while the engine thinks
  bar.classList.toggle('flipped', orientation === 'black');
  $('#evalfill').style.height = `${e.win * 100}%`;
  const text = $('#evaltext');
  text.textContent = e.score.mate !== undefined ? formatScore(e.score, e.win).replace('−', '') : Math.abs(e.score.cp / 100).toFixed(1);
  // The number sits at the end of the side that is better.
  const whiteBetter = e.win >= 0.5;
  const atBottom = whiteBetter === (orientation === 'white');
  text.style.top = atBottom ? 'auto' : '0';
  text.style.bottom = atBottom ? '0' : 'auto';
  text.style.color = whiteBetter ? '#17302d' : '#fff';
}

function clockFor(color: Move['color']) {
  for (let i = ply - 1; i >= 0; i--) {
    const m = review?.moves[i];
    if (m?.color === color) return m.clock;
  }
}

function formatClock(s: number) {
  const t = s < 20 ? s.toFixed(1) : String(Math.floor(s % 60));
  if (s < 20) return `0:${t.padStart(4, '0')}`;
  const hours = Math.floor(s / 3600);
  const minutes = Math.floor((s % 3600) / 60);
  return `${hours ? `${hours}:${String(minutes).padStart(2, '0')}` : minutes}:${t.padStart(2, '0')}`;
}

function renderPlayers() {
  const show = (el: HTMLElement, color: 'white' | 'black') => {
    const clock = clockFor(color);
    el.replaceChildren(
      h('span', { className: `piece ${color}` }), h('strong', {}, game[color].name), h('span', { className: 'muted' }, game[color].rating || ''),
      clock !== undefined && !branchAt ? h('span', { className: 'clock' }, formatClock(clock)) : '');
  };
  show($('#bottom'), orientation);
  show($('#top'), orientation === 'white' ? 'black' : 'white');
}

function renderGuide() {
  const b = $<HTMLButtonElement>('#guide');
  b.hidden = !review;
  if (!review) return;
  const { label } = guide();
  if (b.textContent !== label) b.textContent = label;
  b.disabled = label === 'Checking…' || (label === 'Hint' && fixing!.hints > 1);
  const asked = !!fixing && !fixing.verdict?.correct;
  $('#answer').hidden = !asked;
  for (const el of ['#previous', '#forward', '#flip']) $(el).hidden = asked;
}

/** How far the walk-through is, with a dot for every moment. */
function renderTrack() {
  const walkable = !!review;
  $('#walk').hidden = !walkable;
  $('#layout').classList.toggle('walk', walkable);
  if (!review) return;
  const last = fens.length - 1;
  const at = here();
  const track = $('#track');
  track.setAttribute('aria-valuemax', String(last));
  track.setAttribute('aria-valuenow', String(at));
  track.setAttribute('aria-valuetext', `Move ${at} of ${last}`);
  $('#track .fill').style.width = `${last ? (at / last) * 100 : 0}%`;
  $('#track .spots').replaceChildren(...moments.map((p) => h('i', {
    className: p <= at ? 'past' : '', style: `left: ${(p / last) * 100}%; --c: var(--${settled.get(p) === 'fixed' ? 'best' : review!.moves[p - 1].class})`,
  })));
}

function result(): string {
  const them = you === 'white' ? game.black : game.white;
  if (!you) return `${game.white.name} against ${game.black.name}`;
  if (game.outcome === '1/2-1/2') return `You drew with ${them.name}`;
  return (game.outcome === '1-0') === (you === 'white') ? `You beat ${them.name}` : `You lost to ${them.name}`;
}

/** What to say while a mistake is being fixed. */
function fixWords(f: Fix): (Node | string)[] {
  const m = review!.moves[f.ply - 1];
  const { tried, verdict } = f;
  if (!tried) {
    return [
      h('div', { className: 'headline' }, h('span', {}, `You're ${m.color === 'white' ? 'White' : 'Black'}. What beats `, written(m.san), '?')),
      f.error ? h('p', { className: 'error' }, f.error) : h('p', {}, f.hints > 1 ? 'Play the move the arrow shows.' : f.hints ? 'Move this piece. But where to?' : 'Move a piece to try your idea.')];
  }
  if (!verdict) return [h('div', { className: 'headline' }, `Checking ${tried.san}…`)];
  if (verdict.correct) {
    return [
      h('div', { className: 'headline good' }, h('span', {}, verdict.best ? 'Yes! ' : 'Yes, ', written(tried.san), verdict.best ? ' is the best move' : ' works')),
      m.better ? h('p', {}, ...words(verdict.best ? m.better.text : `The engine's choice: ${m.better.text}`)) : ''];
  }
  const { threat } = verdict;
  return [
    h('div', { className: 'headline bad' }, h('span', {}, 'Not quite. ', written(tried.san), ' has a problem')),
    h('p', {}, ...words([verdict.note, threat?.text].filter(Boolean).join(' ')))];
}

/** What to say about a mistake that is still to be fixed, without giving the answer away. */
function openWords(m: Move): (Node | string)[] {
  const at = ply;
  return [
    h('p', {}, ...(m.cause?.startsWith('misses') ? ['There was something stronger. Can you find it?'] : words(m.note))),
    h('div', { className: 'links' },
      m.threat ? h('button', { className: 'link', onclick: () => watchIdea(m.threat!, at) }, '▶ What happens next') : '',
      h('button', { className: 'link', onclick: () => reveal(at) }, 'Show answer'))];
}

const tone = (c: Class) => (c === 'blunder' ? 'bad' : slips.includes(c) ? 'warn' : 'good');

function intro(r: Review): Node[] {
  const n = moments.length;
  const slipped = moments.filter((p) => slips.includes(r.moves[p - 1].class)).length;
  const found = !n ? 'Nothing here needs fixing. Step through it with the arrows if you like.'
    : !slipped ? `No real mistakes, and ${n === 1 ? 'one move' : `${n} moves`} to be proud of. Have a look!`
    : `I found ${n === 1 ? 'one moment' : `${n} moments`} worth a look. We'll go through ${n === 1 ? 'it' : 'them one by one'}.`;
  return [
    h('div', { className: 'kicker small' }, result()),
    h('div', { className: 'headline' }, you ? `You played with ${Math.round(r[you].accuracy)}% accuracy` : 'Ready when you are'),
    h('p', {}, found),
    h('p', { className: 'muted extra' }, 'You can move the pieces at any time to try your own idea.')];
}

function closing(r: Review): (Node | string)[] {
  const mistakes = moments.filter((p) => r.moves[p - 1].color === you && ['mistake', 'miss', 'blunder'].includes(r.moves[p - 1].class));
  const slipped = mistakes.length;
  const fixed = mistakes.filter((p) => settled.get(p) === 'fixed').length;
  return [
    h('div', { className: 'headline good' }, 'Review complete!'),
    fixed ? h('p', {}, h('strong', {}, `You fixed ${fixed} of ${slipped} ${slipped === 1 ? 'mistake' : 'mistakes'}.`)) : '',
    h('p', {}, slipped ? 'Finding the right move yourself is what makes it stick. Your mistakes are waiting as puzzles.' : 'Clean work. Ready for another one?'),
    h('div', { className: 'buttons' }, slipped ? h('a', { className: 'button', href: '/practice/' }, 'Practice my mistakes') : '', h('a', { className: 'button', href: '/games/' }, 'Pick another game'))];
}

function renderCoach(move: Move | undefined, chess: Chess) {
  const coach = $('#coach');
  const e = evaluation(chess);
  const stand = e && standing(e.win, you);
  const score = e && h('span', { className: 'engine' }, ` ${formatScore(e.score, e.win)}`);
  const pill = stand && !(chess.isCheckmate() && !branchAt) ? h('div', { className: `standing ${stand.tone}${branchAt ? '' : ' extra'}` }, stand.text, score ?? '') : '';
  coach.hidden = !review && !branchAt && !$('#working').hidden;
  if (fixing) return coach.replaceChildren(...fixWords(fixing));
  if (walking) {
    const m = review!.moves[ply - 1];
    const says = m && (m.san.startsWith('O-O-O') ? 'Castles long' : m.san.startsWith('O-O') ? 'Castles short' : speak(m.san));
    return coach.replaceChildren(h('p', { className: 'playing' }, m ? h('strong', {}, `${m.number}${m.color === 'white' ? '.' : '…'} ${m.san}`) : 'From the start', m ? ` ${says}` : ''));
  }
  if (branchAt) {
    coach.replaceChildren(
      h('div', { className: 'headline' }, branchText ? "Here's how it goes" : 'Trying your idea'),
      branchText ? h('p', {}, ...words(branchText)) : '',
      h('p', { className: 'muted' }, ...branch.slice(0, branchAt).flatMap((s) => [written(s.san), ' '])),
      branchError ? h('p', { className: 'error' }, branchError) : '',
      pill || (branchError ? '' : h('div', { className: 'standing' }, 'Thinking…')),
      h('div', { className: 'buttons' }, h('button', { onclick: () => go(home) }, 'Back to the game')));
    return;
  }
  if (!review) return coach.replaceChildren(h('p', { className: 'muted' }, 'Meanwhile you can step through the game, or move a piece to try something.'));
  if (wrapped) return coach.replaceChildren(...closing(review));
  if (!move) return coach.replaceChildren(...intro(review));
  const nth = moments.indexOf(ply);
  coach.replaceChildren(
    h('div', { className: 'kicker' }, h('span', {}, `${you === move.color ? 'Your move' : you ? "Your opponent's move" : move.color === 'white' ? 'White' : 'Black'} ${move.number}`),
      nth >= 0 ? h('span', {}, `${nth + 1} of ${moments.length}`) : ''),
    h('div', { className: `headline ${tone(move.class)}` }, mark(move.class), h('span', {}, written(move.san), ` ${classes[move.class].phrase}`)),
    ...(open(ply) ? [...openWords(move), pill] : explained(move, pill)));
}

function explained(move: Move, pill: Node | string): (Node | string)[] {
  const at = ply;
  return [
    h('p', {}, ...words(move.note)),
    // On phones this stands in for the boxes below, so the board stays in view.
    h('div', { className: 'brief' },
      move.better && slips.includes(move.class) ? h('p', {}, h('strong', {}, 'Better: '), ...words(move.better.text)) : '',
      h('div', { className: 'links' },
        move.better ? h('button', { className: 'link', onclick: () => watchIdea(move.better!, at - 1) }, `▶ Show ${move.better.san[0]}`) : '',
        move.threat ? h('button', { className: 'link', onclick: () => watchIdea(move.threat!, at) }, '▶ What happens next') : '')),
    pill,
    move.better ? ideaView(slips.includes(move.class) ? 'Better was' : 'Slightly better', move.better, 'green',
      () => watchIdea(move.better!, ply - 1), (n) => showIdea(move.better!, ply - 1, n)) : '',
    move.threat ? ideaView('What happens next', move.threat, 'red', () => watchIdea(move.threat!, ply), (n) => showIdea(move.threat!, ply, n)) : '',
    move.spent !== undefined ? h('p', { className: 'muted engine' }, `${move.spent < 10 ? move.spent.toFixed(1) : Math.round(move.spent)} seconds spent`) : ''];
}

/** Plays an explained line by itself. On a phone the board may be off screen. */
function watchIdea(idea: Idea, from: number) {
  halt();
  const top = $('.play').getBoundingClientRect().top;
  if (top < 0) $('.play').scrollIntoView({ behavior: 'smooth' });
  play(ground, idea, (n) => showIdea(idea, from, n));
}

function renderLines() {
  const box = $('#lines');
  if (walking || fixing || open(ply) || open(ply + 1)) return void (box.hidden = true); // it would give the answer away
  const lines = branchAt ? branchLines : review?.positions[ply].lines;
  if (!lines) {
    // Hold the previous lines, dimmed, until the engine answers.
    box.style.opacity = '0.5';
    box.inert = true;
    if (!branchAt || branchError) box.hidden = true;
    return;
  }
  box.style.opacity = '';
  box.inert = false;
  box.hidden = !lines.length;
  box.replaceChildren(...lines.map((l) => h('div', {}, h('strong', {}, formatScore(l.score)),
    h('span', { className: 'pv' }, ...l.san.map((san, i) => h('button', { onclick: () => playLine(l, i + 1) }, san))))));
}

let builtFor: Step[] | undefined;
const moveButtons: HTMLButtonElement[] = [];

function buildMoves() {
  builtFor = steps;
  moveButtons.length = 0;
  const pairs: HTMLElement[] = [];
  const [, firstTurn, , , , firstNumber] = fens[0].split(' ');
  const offset = firstTurn === 'b' ? 1 : 0;
  steps.forEach((s, i) => {
    if (!pairs.length || (i + offset) % 2 === 0) {
      pairs.push(h('div', { className: 'pair' }, h('span', { className: 'muted' }, `${Number(firstNumber) + pairs.length}.`)));
      if (i === 0 && offset) pairs[0].append(h('span', { className: 'muted' }, '…'));
    }
    const m = review?.moves[i];
    const p = review?.positions[i + 1];
    const b = h('button', { onclick: () => go(i + 1) }, s.san,
      m && !quiet.includes(m.class) ? mark(m.class) : '', p ? h('small', { className: 'engine' }, formatScore(p.score, p.win)) : '');
    moveButtons.push(b);
    pairs[pairs.length - 1].append(b);
  });
  $('#moves').replaceChildren(...pairs,
    h('p', { className: 'end muted' }, `${game.outcome.replace('1/2-1/2', '½–½').replace('-', '–')} by ${formatReason(game.reason)}`));
}

function renderMoves() {
  if (builtFor !== steps) buildMoves();
  const box = $('#moves');
  moveButtons.forEach((b, i) => (i === ply - 1 ? b.setAttribute('aria-current', 'true') : b.removeAttribute('aria-current')));
  const row = moveButtons[ply - 1]?.parentElement;
  if (!row) box.scrollTop = 0;
  else if (row.offsetTop < box.scrollTop + 30 || row.offsetTop + row.offsetHeight > box.scrollTop + box.clientHeight - 30) {
    box.scrollTop = row.offsetTop - box.clientHeight / 2;
  }
}

function renderSummary(r: Review) {
  const count = (c: Class, color: 'white' | 'black') => {
    const n = r[color].counts[c] ?? 0;
    return h('td', {}, n ? h('button', { onclick: () => nextOf(c, color), title: 'Go to the next one' }, n) : h('span', { className: 'muted' }, 0));
  };
  const theirs = game.white.chesscom !== null && game.black.chesscom !== null
    ? ` chess.com's own review gave ${game.white.chesscom.toFixed(1)} and ${game.black.chesscom.toFixed(1)}.` : '';
  const again = h('button', { onclick: () => startReview('deep') }, 'Review again, deeper');
  const box = $('#summary');
  box.hidden = false;
  box.replaceChildren(
    h('table', {},
      h('thead', {}, h('tr', {}, h('th'), h('th', { scope: 'col' }, game.white.name), h('th', { scope: 'col' }, game.black.name))),
      h('tbody', {},
        h('tr', { className: 'big' }, h('th', { scope: 'row' }, 'Accuracy'), h('td', {}, `${Math.round(r.white.accuracy)}%`), h('td', {}, `${Math.round(r.black.accuracy)}%`)),
        ...(Object.keys(classes) as Class[]).filter((c) => r.white.counts[c] || r.black.counts[c]).map((c) =>
          h('tr', {}, h('th', { scope: 'row' }, h('span', {}, mark(c), classes[c].label)), count(c, 'white'), count(c, 'black'))))),
    h('p', { className: 'muted engine' }, `${r.engine}, ${r.nodes.toLocaleString()} nodes per position.${theirs}`),
    r.nodes < 2_000_000 ? h('div', { className: 'buttons engine' }, again) : '');
}

// --- reviewing ---

async function startReview(preset: string) {
  const error = $('#review-error');
  error.textContent = '';
  try {
    await api(`/games/${id}/review`, { method: 'POST', body: { preset } });
    await watch();
  } catch (e) {
    $('#start').hidden = false;
    error.textContent = message(e);
  }
}

/** Follows the review of this game, if there is one, and shows it when done. */
async function watch() {
  let seen = false;
  for (;;) {
    const state = await api<State>('/state');
    username = state.username;
    const at = state.jobs.findIndex((j) => j.gameId === id);
    const job = state.jobs[at];
    if (job?.state === 'failed') {
      $('#working').hidden = true;
      $('#start').hidden = false;
      $('#review-error').textContent = `The review failed: ${job.error}`;
      return;
    }
    if (!job) break;
    seen = true;
    $('#start').hidden = true;
    $('#working').hidden = false;
    const ahead = state.jobs.slice(0, at).filter((j) => j.state !== 'failed').length;
    $('#working-text').textContent = job.state === 'queued' ? `In line behind ${ahead} ${ahead === 1 ? 'game' : 'games'}` : `Reviewing position ${job.done} of ${job.total || '…'}`;
    const bar = $<HTMLProgressElement>('#working-bar');
    bar.max = job.total || 1;
    bar.value = job.done;
    await new Promise((r) => setTimeout(r, 700));
  }
  $('#working').hidden = true;
  if (seen) {
    load(await api<Game>(`/games/${id}`));
    leaveBranch();
  }
  showReview();
}

let chat: ReturnType<typeof createChat> | undefined;
let graphFor: Review | undefined;
function showReview() {
  $('#start').hidden = !!review;
  moments = review ? pickMoments(review) : [];
  if (review && graphFor !== review) {
    graphFor = review;
    const svg = $('#graph svg');
    svg.replaceWith(svg.cloneNode()); // drops the listeners of an older review
    moveGraph = createGraph(review, go);
    renderSummary(review);
    chat ??= createChat(id, {
      where: () => ({ ply, line: branch.slice(0, branchAt).map((s) => s.san) }),
      show: (idea, from) => watchIdea(idea, from),
      fen: (at) => fens[at],
    });
  }
  render();
}

// --- start ---

$('#previous').addEventListener('click', () => step(-1));
$('#forward').addEventListener('click', () => step(1));
$('#guide').addEventListener('click', () => guide().act());
$('#answer').addEventListener('click', () => fixing && reveal(fixing.ply));
$('#track').addEventListener('click', (e) => {
  if (!moments.length) return;
  const box = $('#track').getBoundingClientRect();
  const at = ((e.clientX - box.left) / box.width) * (fens.length - 1);
  go(moments.reduce((a, b) => (Math.abs(b - at) < Math.abs(a - at) ? b : a)));
});
// On phones the coach is docked at the bottom. It makes way once you scroll on to the rest of the page.
new IntersectionObserver(([e]) => $('#layout').classList.toggle('away', !e.isIntersecting), { threshold: 0.35 }).observe($('.board-row'));
const flip = () => { orientation = orientation === 'white' ? 'black' : 'white'; render(); };
$('#flip').addEventListener('click', flip);
$('#review').addEventListener('click', () => startReview($<HTMLSelectElement>('#preset').value));

let detailed = false;
try { detailed = localStorage.getItem('engine-details') === 'on'; } catch {} // storage may be blocked
function showDetails() {
  $('#layout').classList.toggle('detailed', detailed);
  $('#details').textContent = detailed ? 'Hide engine details' : 'Show engine details';
  $('#details').setAttribute('aria-pressed', String(detailed));
}
$('#details').addEventListener('click', () => {
  detailed = !detailed;
  try { localStorage.setItem('engine-details', detailed ? 'on' : 'off'); } catch {}
  showDetails();
});
showDetails();

document.addEventListener('keydown', (e) => {
  if (!game || e.ctrlKey || e.metaKey || e.altKey || (e.target as HTMLElement).closest?.('select, input, textarea')) return;
  const action = {
    ArrowLeft: () => step(-1), ArrowRight: () => step(1), Home: () => go(0), End: () => go(fens.length - 1), f: flip, n: () => review && guide().act(),
  }[e.key];
  if (!action) return;
  e.preventDefault();
  action();
});

try {
  const [g, state] = await Promise.all([api<Game>(`/games/${id}`), api<State>('/state')]);
  username = state.username;
  load(g);
  you = isUser(g.white, username) ? 'white' : isUser(g.black, username) ? 'black' : undefined;
  orientation = you ?? 'white';
  $('#title').textContent = document.title = result();
  $('#subtitle').replaceChildren(
    [`By ${formatReason(g.reason)}`, formatDate(g.endTime), formatTimeControl(g.timeControl), g.opening].filter(Boolean).join(', '), ' ',
    g.url.startsWith('http') ? h('a', { href: g.url, target: '_blank', rel: 'noreferrer' }, 'Open on chess.com') : '');
  $('#layout').hidden = false;
  ply = Math.max(0, Math.min(fens.length - 1, Number(params.get('ply')) || 0));
  if (ply) settled.set(ply, 'seen'); // the page that links here has already told
  if (state.engineError) {
    $('#review-error').textContent = state.engineError;
    $<HTMLButtonElement>('#review').disabled = true;
  }
  ground.redrawAll();
  render();
  await watch();
} catch (e) {
  $('#title').textContent = 'Could not open this game';
  $('#subtitle').textContent = message(e);
}
