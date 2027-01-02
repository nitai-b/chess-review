import { $, api, autoStatus, dots, formatReason, h, isUser, mark, message, type Game, type Move, type State, type Today } from './api';
import { createBoard, moveShapes, squares } from './board';
import { move as written, words } from './san';

interface Span { games: number; moves: number; count: number }
interface Home {
  latest?: Game;
  worst?: { ply: number; fen: string; move: Move } | null;
  practice: { due: number; fresh: number; learned: number; total: number };
  today: Today;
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
    box.replaceChildren(h('h2', {}, 'No games yet'), h('p', {}, 'Your finished chess.com games will show up here.'));
    return;
  }
  const white = isUser(g.white, username);
  const [me, them] = white ? [g.white, g.black] : [g.black, g.white];
  const result = g.outcome === '1/2-1/2' ? 'drew with' : (g.outcome === '1-0') === white ? 'beat' : 'lost to';
  const reviewed = me.accuracy !== null;
  const story = `You ${result} ${them.name} ${ago(g.endTime)}, by ${formatReason(g.reason)}`;
  box.replaceChildren(
    h('h2', {}, reviewed ? `${story}. You played with ${Math.round(me.accuracy!)}% accuracy.` : `${story}.`),
    worst ? h('div', { className: 'mistake' }, mark(worst.move.class), h('span', {}, 'Your costliest move was ', written(worst.move.san))) : '',
    worst ? h('p', {}, ...words(worst.move.note)) : '',
    reviewed && !worst ? h('p', {}, 'No mistakes worth mentioning. Well played!') : '',
    reviewed ? '' : h('p', {}, state?.auto.on ? "I'm going to look at it now. Check back in a few minutes." : "I haven't reviewed it yet."),
    h('div', { className: 'buttons' },
      h('a', { className: 'button primary', href: `/game/?id=${g.id}` }, reviewed ? 'Walk me through it' : 'Open the game')));
  if (worst) {
    link.href = `/game/?id=${g.id}&ply=${worst.ply}`;
    link.setAttribute('aria-label', 'See this move in the game');
    board ??= createBoard($('#board'), () => {});
    board.set({
      fen: worst.fen, orientation: white ? 'white' : 'black', lastMove: squares(worst.move.uci),
      movable: { color: undefined }, draggable: { enabled: false }, selectable: { enabled: false },
      drawable: { enabled: false, autoShapes: moveShapes(worst.move) },
    });
    board.redrawAll();
  }
}

function showPractice({ practice: p, today }: Home) {
  const ready = p.due + p.fresh;
  const done = today.done >= today.goal;
  const text = !p.total ? 'I turn your mistakes into puzzles. They show up once a game is reviewed.'
    : done ? 'Done for today. Nice work! You can always do more.'
    : today.done ? `${today.goal - today.done} more to go today.`
    : ready ? `${today.goal} quick puzzles from your own games.` : 'Nothing is due right now. Come back later.';
  $('#practice').replaceChildren(
    h('h2', {}, 'Daily practice'),
    h('p', {}, text),
    p.total ? dots(today) : '',
    today.streak > 1 ? h('p', { className: 'muted' }, `${today.streak} days in a row`) : '',
    ready ? h('div', { className: 'buttons' }, h('a', { className: `button${done ? '' : ' primary'}`, href: '/practice/' }, done ? 'Do a few more' : today.done ? 'Keep going' : 'Start')) : '');
}

function showHanging({ hanging: { recent, before, change } }: Home) {
  const every = (s: Span) => Math.round(s.moves / s.count);
  const now = recent.count ? `You leave a piece hanging about once every ${every(recent)} moves.` : "You haven't left a piece hanging lately.";
  const then = before.count ? `once every ${every(before)}` : 'almost never';
  const trend = {
    better: `It used to be ${then}. You're getting safer!`,
    worse: `It used to be ${then}. Before you move, check what is left undefended.`,
    same: `Before that it was ${then}. That's too close to call a trend.`,
    '': "I'll show how this changes after 40 reviewed games.",
  }[change];
  $('#hanging').replaceChildren(h('h2', {}, 'Piece safety'), ...(recent.moves
    ? [h('p', {}, now), h('p', { className: 'muted' }, trend), h('p', {}, h('a', { href: '/progress/' }, 'See your progress'))]
    : [h('p', { className: 'muted' }, 'This fills in once a few games are reviewed.')]));
}

const hour = new Date().getHours();
$('#hello').textContent = hour >= 5 && hour < 12 ? 'Good morning!' : hour >= 12 && hour < 18 ? 'Good afternoon!' : 'Good evening!';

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
    const status = state.sync.error ? `Could not check for new games: ${state.sync.error}` : autoStatus(state);
    $('#auto').replaceChildren(status, ' ', status ? h('a', { href: '/games/#background' }, 'Change') : '');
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
