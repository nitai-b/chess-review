import { Chessground } from '@lichess-org/chessground';
import type { DrawShape } from '@lichess-org/chessground/draw';
import type { Key } from '@lichess-org/chessground/types';
import { Chess, type Square } from 'chess.js';
import {
  $, api, classes, formatDate, formatReason, formatScore, formatTimeControl, h, isUser, mark, message,
  type Class, type Game, type Line, type Move, type Position, type Review, type State,
} from './api';
import { createGraph } from './graph';

const slips: Class[] = ['inaccuracy', 'mistake', 'miss', 'blunder'];
const quiet: Class[] = ['best', 'excellent', 'good', 'book', 'forced']; // no mark in the move list
const params = new URLSearchParams(location.search);
const id = Number(params.get('id'));

interface Step { san: string; uci: string; fen: string }

let game: Game;
let username = '';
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
let asking: AbortController | undefined;

const ground = Chessground($('#board'), {
  animation: { duration: 180 },
  movable: { free: false, showDests: true, events: { after: (from, to) => tryMove(from, to) } },
  premovable: { enabled: false },
  drawable: { brushes: {
    green: { key: 'g', color: '#2f7d3b', opacity: 1, lineWidth: 11 },
    red: { key: 'r', color: '#882020', opacity: 1, lineWidth: 10 },
    blue: { key: 'b', color: '#003088', opacity: 1, lineWidth: 10 },
    yellow: { key: 'y', color: '#e68f00', opacity: 1, lineWidth: 10 },
  } },
});

const squares = (uci: string) => [uci.slice(0, 2), uci.slice(2, 4)] as [Key, Key];
const numbered = (m: Move) => `${m.number}${m.color === 'white' ? '.' : '…'} ${m.san}`;
const currentFen = () => (branchAt ? branch[branchAt - 1].fen : fens[ply]);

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
  leaveBranch();
  ply = Math.max(0, Math.min(fens.length - 1, to));
  render();
}

function leaveBranch() {
  asking?.abort();
  branch = [];
  branchAt = 0;
  branchLines = undefined;
  branchError = '';
}

function step(by: 1 | -1) {
  if (!branch.length) return go(ply + by);
  if (by < 0 && branchAt <= 1) return go(ply);
  const next = Math.min(branch.length, branchAt + by);
  if (next === branchAt) return;
  branchAt = next;
  showBranch();
}

function tryMove(from: Key, to: Key) {
  const chess = new Chess(currentFen());
  const m = chess.move({ from: from as Square, to: to as Square, promotion: 'q' });
  const known = branch[branchAt];
  if (!branchAt && steps[ply]?.uci === m.lan) return go(ply + 1); // that was the game move
  if (known?.uci !== m.lan) branch = [...branch.slice(0, branchAt), { san: m.san, uci: m.lan, fen: chess.fen() }];
  branchAt++;
  showBranch();
}

/** Puts the first `count` moves of an engine line on the board. */
function playLine(line: Line, count: number) {
  const chess = new Chess(currentFen());
  const added = line.san.map((san) => {
    const m = chess.move(san);
    return { san: m.san, uci: m.lan, fen: chess.fen() };
  });
  branch = [...branch.slice(0, branchAt), ...added];
  branchAt += count;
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

function nextSlip() {
  if (!review) return;
  const isSlip = (i: number) => slips.includes(review!.moves[i].class);
  const order = review.moves.map((_, i) => (ply + i) % review!.moves.length);
  const found = order.find(isSlip);
  if (found !== undefined) go(found + 1);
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
  const last = branchAt ? branch[branchAt - 1] : steps[ply - 1];
  const dests = new Map<Key, Key[]>();
  for (const m of chess.moves({ verbose: true })) dests.set(m.from, [...(dests.get(m.from) ?? []), m.to]);

  const move = branchAt ? undefined : review?.moves[ply - 1];
  const better = move && !['brilliant', 'great', 'best', 'book', 'forced'].includes(move.class)
    ? review!.positions[ply - 1].lines[0] : undefined;
  const shapes: DrawShape[] = [];
  if (better) {
    const [orig, dest] = squares(better.uci);
    shapes.push({ orig, dest, brush: 'green' });
  }
  if (move) {
    const color = getComputedStyle(document.documentElement).getPropertyValue(`--${move.class}`).trim();
    shapes.push({ orig: squares(move.uci)[1], label: { text: classes[move.class].glyph, fill: color } });
  }
  ground.set({
    fen, orientation, turnColor: turn, check: chess.inCheck(),
    lastMove: last ? squares(last.uci) : undefined,
    movable: { color: turn, dests },
    drawable: { autoShapes: shapes },
  });

  renderEval(chess);
  renderPlayers();
  renderCoach(move, better, chess);
  renderLines();
  renderMoves();
  moveGraph?.(ply);
  const atEnd = branchAt ? branchAt === branch.length : ply === fens.length - 1;
  $<HTMLButtonElement>('#forward').disabled = $<HTMLButtonElement>('#last').disabled = atEnd;
  $<HTMLButtonElement>('#previous').disabled = $<HTMLButtonElement>('#first').disabled = !branchAt && ply === 0;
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
  text.style.color = whiteBetter ? '#17202a' : '#fff';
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
      h('span', { className: `piece ${color}` }), h('strong', {}, game[color].name), h('span', { className: 'muted' }, game[color].rating),
      clock !== undefined && !branchAt ? h('span', { className: 'clock' }, formatClock(clock)) : '');
  };
  show($('#bottom'), orientation);
  show($('#top'), orientation === 'white' ? 'black' : 'white');
}

function renderCoach(move: Move | undefined, better: Line | undefined, chess: Chess) {
  const coach = $('#coach');
  const e = evaluation(chess);
  const score = e && h('span', { className: 'eval' }, formatScore(e.score, e.win));
  if (branchAt) {
    coach.replaceChildren(
      h('div', { className: 'headline' }, 'Trying a line', score ?? ''),
      h('p', {}, branch.slice(0, branchAt).map((s) => s.san).join(' ')),
      branchError ? h('p', { className: 'error' }, branchError) : '',
      h('button', { onclick: () => go(ply) }, 'Back to the game'));
    return;
  }
  if (!review) {
    coach.replaceChildren(h('p', { className: 'muted' }, 'You can already step through the game, or move a piece to see what the engine thinks.'));
    return;
  }
  if (!move) {
    coach.replaceChildren(
      h('div', { className: 'headline' }, review.opening?.name ?? 'Starting position', score ?? ''),
      h('p', { className: 'muted' }, 'Step through with the arrow keys, or move a piece to try your own idea.'));
    return;
  }
  coach.replaceChildren(
    h('div', { className: 'headline' }, mark(move.class), h('span', {}, `${numbered(move)} ${classes[move.class].phrase}`), score ?? ''),
    h('p', {}, move.note),
    better ? h('p', {}, slips.includes(move.class) ? 'Best was ' : 'The engine prefers ', h('strong', {}, better.san[0]), ` (${formatScore(better.score)}).`) : '',
    move.spent !== undefined ? h('p', { className: 'muted' }, `${move.spent < 10 ? move.spent.toFixed(1) : Math.round(move.spent)} seconds spent`) : '');
}

function renderLines() {
  const box = $('#lines');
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
      m && !quiet.includes(m.class) ? mark(m.class) : '', p ? h('small', {}, formatScore(p.score, p.win)) : '');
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
        h('tr', { className: 'big' }, h('th', { scope: 'row' }, 'Accuracy'), h('td', {}, r.white.accuracy.toFixed(1)), h('td', {}, r.black.accuracy.toFixed(1))),
        ...(Object.keys(classes) as Class[]).map((c) =>
          h('tr', {}, h('th', { scope: 'row' }, h('span', {}, mark(c), classes[c].label)), count(c, 'white'), count(c, 'black'))))),
    h('p', { className: 'muted' }, `${r.engine}, ${r.nodes.toLocaleString()} nodes per position.${theirs}`),
    r.nodes < 2_000_000 ? h('div', { className: 'row' }, again) : '');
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

let graphFor: Review | undefined;
function showReview() {
  $('#start').hidden = !!review;
  $('#slip').hidden = !review?.moves.some((m) => slips.includes(m.class));
  if (review && graphFor !== review) {
    graphFor = review;
    const svg = $('#graph svg');
    svg.replaceWith(svg.cloneNode()); // drops the listeners of an older review
    moveGraph = createGraph(review, go);
    renderSummary(review);
  }
  render();
}

// --- start ---

$('#first').addEventListener('click', () => go(branchAt ? ply : 0));
$('#previous').addEventListener('click', () => step(-1));
$('#forward').addEventListener('click', () => step(1));
$('#last').addEventListener('click', () => go(fens.length - 1));
$('#slip').addEventListener('click', nextSlip);
const flip = () => { orientation = orientation === 'white' ? 'black' : 'white'; render(); };
$('#flip').addEventListener('click', flip);
$('#review').addEventListener('click', () => startReview($<HTMLSelectElement>('#preset').value));

document.addEventListener('keydown', (e) => {
  if (!game || e.ctrlKey || e.metaKey || e.altKey || (e.target as HTMLElement).closest?.('select, input')) return;
  const action = {
    ArrowLeft: () => step(-1), ArrowRight: () => step(1), Home: () => go(0), End: () => go(fens.length - 1), f: flip, n: nextSlip,
  }[e.key];
  if (!action) return;
  e.preventDefault();
  action();
});

try {
  const [g, state] = await Promise.all([api<Game>(`/games/${id}`), api<State>('/state')]);
  username = state.username;
  load(g);
  orientation = isUser(g.black, username) ? 'black' : 'white';
  document.title = `${g.white.name} vs ${g.black.name}`;
  $('#title').textContent = document.title;
  $('#subtitle').replaceChildren(
    [formatDate(g.endTime), formatTimeControl(g.timeControl), g.rated ? 'rated' : 'casual', g.opening].filter(Boolean).join(', '), ' ',
    h('a', { href: g.url, target: '_blank', rel: 'noreferrer' }, 'Open on chess.com'));
  $('#layout').hidden = false;
  ply = Math.max(0, Math.min(fens.length - 1, Number(params.get('ply')) || 0));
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
