import { $, api, autoStatus, formatReason, formatTimeControl, h, isUser, mark, message, type Game, type Move, type State } from './api';
import { createBoard, moveShapes, squares } from './board';

interface Span { games: number; moves: number; count: number }
interface Home {
  latest?: Game;
  worst?: { ply: number; fen: string; move: Move } | null;
  practice: { due: number; fresh: number; learned: number; total: number };
  hanging: { recent: Span; before: Span; change: '' | 'better' | 'worse' | 'same' };
}

let board: ReturnType<typeof createBoard> | undefined;
let state: State | undefined;
let shown = '';
let timer: number | undefined;

function ago(unix: number): string {
  const minutes = Math.max(0, Math.round((Date.now() / 1000 - unix) / 60));
  const format = new Intl.RelativeTimeFormat('en', { numeric: 'auto' });
  if (minutes < 60) return format.format(-minutes, 'minute');
  if (minutes < 60 * 24) return format.format(-Math.round(minutes / 60), 'hour');
  return format.format(-Math.round(minutes / 60 / 24), 'day');
}

function showLatest({ latest: g, worst }: Home, username: string) {
  const link = $<HTMLAnchorElement>('#board-link');
  const box = $('#latest-text');
  link.hidden = !worst;
  if (!g) {
    box.replaceChildren(h('h2', {}, 'No games yet'), h('p', { className: 'muted' }, 'Your finished chess.com games will show up here.'));
    return;
  }
  const white = isUser(g.white, username);
  const [me, them] = white ? [g.white, g.black] : [g.black, g.white];
  const result = g.outcome === '1/2-1/2' ? 'Draw against' : (g.outcome === '1-0') === white ? 'Won against' : 'Lost to';
  const href = `/game/?id=${g.id}${worst ? `&ply=${worst.ply}` : ''}`;
  const reviewed = me.accuracy !== null;
  box.replaceChildren(
    h('p', { className: 'muted' }, `Your latest game, ${ago(g.endTime)}`),
    h('h2', {}, `${result} ${them.name} (${them.rating})`),
    h('p', { className: 'muted' }, `By ${formatReason(g.reason)}, ${formatTimeControl(g.timeControl)}, as ${white ? 'White' : 'Black'}`),
    reviewed ? h('p', {}, h('strong', {}, me.accuracy!.toFixed(1)), ' accuracy') : '',
    worst ? h('div', { className: 'mistake' }, mark(worst.move.class), `${worst.move.number}${white ? '.' : '…'} ${worst.move.san} was your biggest mistake`) : '',
    worst ? h('p', {}, worst.move.note) : '',
    reviewed && !worst ? h('p', {}, 'No mistakes worth mentioning. Well played.') : '',
    reviewed ? '' : h('p', {}, state?.auto.on ? 'The review will be here shortly.' : 'Not reviewed yet.'),
    h('a', { className: 'button', href }, worst ? 'See it in the game' : 'Open the game'));
  if (worst) {
    link.href = href;
    link.setAttribute('aria-label', 'Open this position');
    board ??= createBoard($('#board'), () => {});
    board.set({
      fen: worst.fen, orientation: white ? 'white' : 'black', lastMove: squares(worst.move.uci),
      movable: { color: undefined }, draggable: { enabled: false }, selectable: { enabled: false },
      drawable: { enabled: false, autoShapes: moveShapes(worst.move) },
    });
    board.redrawAll();
  }
}

function showPractice({ practice: p }: Home) {
  const ready = p.due + p.fresh;
  $('#practice').replaceChildren(
    h('h2', {}, 'Practice'),
    h('p', { className: 'big' }, ready.toLocaleString()),
    h('p', { className: 'muted' }, ready ? `positions ready: ${p.due} to repeat, ${p.fresh} new` : p.total ? 'Nothing due right now' : 'Positions come from reviewed games'),
    ready ? h('a', { className: 'button', href: '/practice/' }, 'Practice now') : '');
}

function showHanging({ hanging: { recent, before, change } }: Home) {
  const rate = (s: Span) => (s.moves ? ((100 * s.count) / s.moves).toFixed(1) : '–');
  const verdict = {
    better: `Down from ${rate(before)} before. You are hanging fewer pieces.`,
    worse: `Up from ${rate(before)} before. Check what is undefended before you move.`,
    same: `About the same as before (${rate(before)}).`,
    '': 'It takes 40 reviewed games to show a trend.',
  }[change];
  $('#hanging').replaceChildren(
    h('h2', {}, 'Pieces left hanging'),
    h('p', { className: 'big' }, rate(recent)),
    h('p', { className: 'muted' }, `per 100 moves, last ${recent.games} reviewed games`),
    h('p', {}, verdict));
}

async function poll() {
  clearTimeout(timer);
  try {
    state = await api<State>('/state');
    if (!state.username) return location.replace('/games/');
    // Only a sync or a finished review can change what is on the page.
    const key = [state.username, state.sync.at, state.auto.left, state.auto.on].join();
    if (key !== shown) {
      const home = await api<Home>('/home');
      $('#home').hidden = false;
      showLatest(home, state.username);
      showPractice(home);
      showHanging(home);
      shown = key;
    }
    $('#auto').textContent = state.sync.error ? `Could not check for new games: ${state.sync.error}` : autoStatus(state);
    $('#error').textContent = '';
  } catch (e) {
    $('#error').textContent = message(e);
  }
  timer = window.setTimeout(poll, 5000);
}

// A phone app comes back from the background showing old data.
document.addEventListener('visibilitychange', () => {
  if (!document.hidden) {
    shown = '';
    poll();
  } else clearTimeout(timer);
});

poll();
