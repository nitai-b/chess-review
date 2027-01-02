import { $, api, formatDate, h, message, type Played, type State } from './api';

const NS = 'http://www.w3.org/2000/svg';
const FEW = 5; // reviewed games a month needs before its average says much
const LATELY = 50; // games compared with as many before them
const ENOUGH = 20; // the fewest to compare
const SURE = 1.5; // standard errors before we call it a change, as on Home

interface Month { at: Date; games: Played[]; reviewed: Played[]; rating?: number; accuracy?: number; blunders?: number }

const filters = $<HTMLFormElement>('#filters');
const time = filters.elements.namedItem('time') as HTMLSelectElement;
const period = filters.elements.namedItem('months') as HTMLSelectElement;
let games: Played[] = [];

const mean = (v: number[]) => v.reduce((a, b) => a + b, 0) / v.length;
const date = (g: Played) => new Date(g.endTime * 1000);
/** Months since year 0, in the player's own time zone. */
const monthOf = (d: Date) => d.getFullYear() * 12 + d.getMonth();
const monthName = (d: Date, year = true) => d.toLocaleDateString(undefined, { month: 'short', ...(year && { year: 'numeric' }) });
const plural = (n: number, word: string) => `${n.toLocaleString()} ${word}${n === 1 ? '' : 's'}`;

function byMonth(list: Played[]): Month[] {
  const first = monthOf(date(list[0]));
  const months: Month[] = Array.from({ length: monthOf(date(list[list.length - 1])) - first + 1 },
    (_, i) => ({ at: new Date(0, first + i - 1900 * 12), games: [], reviewed: [] }));
  for (const g of list) months[monthOf(date(g)) - first].games.push(g);
  for (const m of months) {
    m.reviewed = m.games.filter((g) => g.accuracy !== null);
    m.rating = m.games.filter((g) => g.rated).pop()?.rating;
    if (!m.reviewed.length) continue;
    m.accuracy = mean(m.reviewed.map((g) => g.accuracy!));
    m.blunders = mean(m.reviewed.map((g) => g.blunders));
  }
  return months;
}

/* --- charts --- */

function svg(tag: string, attrs: Record<string, string | number>, text?: string) {
  const el = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, String(v));
  if (text !== undefined) el.textContent = text;
  return el;
}

/** About four round numbers that cover the range. */
function ticks(low: number, high: number): number[] {
  const rough = Math.max(high - low, 1e-9) / 3;
  const unit = 10 ** Math.floor(Math.log10(rough));
  const step = [1, 2, 5, 10].map((n) => n * unit).find((s) => s >= rough)!;
  const from = Math.floor(low / step + 1e-9);
  return Array.from({ length: Math.ceil(high / step - 1e-9) - from + 1 }, (_, i) => +((from + i) * step).toFixed(6));
}

interface Point { at: number; value: number; title: string; note: string; few?: boolean } // `at` in months from the left
interface Chart { kind: 'line' | 'columns'; label: string; months: Month[]; points: Point[]; marks: number[]; format: (v: number) => string }

const redraw = new Map<Element, () => void>();
const resized = new ResizeObserver((all) => all.forEach((e) => redraw.get(e.target)?.()));

function chart(figure: HTMLElement, c: Chart) {
  const old = figure.querySelector('.plot');
  if (old) {
    resized.unobserve(old);
    redraw.delete(old);
    old.remove();
  }
  const { points, marks, months } = c;
  if (!points.length) {
    figure.append(h('p', { className: 'plot muted' }, c.kind === 'line' ? 'No rated games in this period.' : 'This fills in once your games are reviewed.'));
    return;
  }
  const root = svg('svg', { tabindex: 0, role: 'img', 'aria-label': `${c.label}. The same numbers are in the table below.` }) as SVGSVGElement;
  const tip = h('div', { className: 'read', hidden: true });
  const plot = h('div', { className: 'plot' }, root, tip);
  plot.setAttribute('aria-live', 'polite');
  figure.append(plot);

  const columns = c.kind === 'columns';
  const height = columns ? 190 : 230;
  const top = 24, bottom = height - 24, left = 42;
  const low = marks[0], high = marks[marks.length - 1];
  const y = (v: number) => bottom - ((v - low) / (high - low)) * (bottom - top);
  let width = 0, slot = 0, chosen = -1;
  let shapes: SVGElement[] = [];
  let cross: SVGElement, dot: SVGElement;
  const x = (at: number) => left + at * slot;

  function draw() {
    if (!plot.clientWidth || plot.clientWidth === width) return;
    width = plot.clientWidth;
    slot = (width - left - (columns ? 4 : 36)) / months.length; // a line has its last value beside it
    root.setAttribute('viewBox', `0 0 ${width} ${height}`);
    root.setAttribute('height', String(height));
    const every = Math.ceil(38 / slot);
    const axis = [
      ...marks.flatMap((v) => [svg('line', { class: 'grid', x1: left, x2: width, y1: y(v), y2: y(v) }), svg('text', { x: left - 6, y: y(v) + 4, 'text-anchor': 'end' }, c.format(v))]),
      // Counted from the right, so the latest month always has its name.
      ...months.flatMap((m, i) => ((months.length - 1 - i) % every ? [] : [svg('text', { x: x(i + 0.5), y: height - 5, 'text-anchor': 'middle' }, monthName(m.at, false))])),
    ];
    const last = points[points.length - 1];
    if (columns) {
      const w = Math.min(24, Math.max(2, slot - 4));
      shapes = points.map((p) => {
        const up = Math.max(0, bottom - y(p.value)), r = Math.min(4, up, w / 2);
        return svg('path', { class: `column${p.few ? ' few' : ''}`, d: `M${x(p.at) - w / 2} ${bottom}v${-(up - r)}q0 ${-r} ${r} ${-r}h${w - 2 * r}q${r} 0 ${r} ${r}v${up - r}z` });
      });
      const ends = last.at - points[0].at > 2 ? [points[0], last] : [last];
      // A number is wider than its bar, so it goes above the bars next to it too.
      const clear = (p: Point) => Math.min(...points.filter((q) => Math.abs(q.at - p.at) * slot < 17 + w / 2).map((q) => y(q.value)));
      root.replaceChildren(...axis, ...shapes, ...ends.map((p) => svg('text', { class: 'value', x: Math.min(x(p.at), width - 17), y: clear(p) - 6, 'text-anchor': 'middle' }, c.format(p.value))));
    } else {
      cross = svg('line', { class: 'cross', y1: top, y2: bottom, visibility: 'hidden' });
      dot = svg('circle', { class: 'dot', r: 6, cx: x(last.at), cy: y(last.value) });
      root.replaceChildren(...axis, cross,
        svg('path', { class: 'line', d: points.map((p, i) => `${i ? 'L' : 'M'}${x(p.at).toFixed(1)} ${y(p.value).toFixed(1)}`).join('') }), dot,
        svg('text', { class: 'value', x: x(last.at) + 9, y: y(last.value) + 5 }, c.format(last.value)));
    }
    choose(-1);
  }

  function choose(i: number) {
    chosen = i;
    tip.hidden = i < 0;
    if (columns) shapes.forEach((s, k) => s.classList.toggle('on', k === i));
    else {
      const p = points[i] ?? points[points.length - 1];
      cross.setAttribute('visibility', i < 0 ? 'hidden' : 'visible');
      for (const k of ['x1', 'x2']) cross.setAttribute(k, String(x(p.at)));
      dot.setAttribute('cx', String(x(p.at)));
      dot.setAttribute('cy', String(y(p.value)));
    }
    if (i < 0) return;
    const p = points[i];
    tip.replaceChildren(h('strong', {}, p.title), p.note);
    // Beside the point, not over it.
    const px = x(p.at), w = tip.offsetWidth;
    tip.style.left = `${Math.max(0, px + 14 + w <= width ? px + 14 : px - 14 - w)}px`;
  }

  const point = (e: PointerEvent) => {
    const at = (e.clientX - root.getBoundingClientRect().left - left) / slot;
    let best = 0;
    points.forEach((p, i) => { if (Math.abs(p.at - at) < Math.abs(points[best].at - at)) best = i; });
    choose(best);
  };
  root.addEventListener('pointermove', point);
  root.addEventListener('pointerdown', point);
  // A finger leaves as soon as it lifts; what it showed stays until a tap elsewhere.
  root.addEventListener('pointerleave', (e) => { if (e.pointerType === 'mouse') choose(-1); });
  root.addEventListener('blur', () => choose(-1));
  root.addEventListener('keydown', (e) => {
    const step = { ArrowLeft: -1, ArrowRight: 1 }[e.key];
    if (e.key === 'Escape') choose(-1);
    if (!step) return;
    e.preventDefault();
    choose(chosen < 0 ? points.length - 1 : Math.min(points.length - 1, Math.max(0, chosen + step)));
  });

  redraw.set(plot, draw);
  resized.observe(plot);
  draw();
}

/* --- words --- */

/** How the latest games compare with as many before: 1 better, -1 worse, 0 too close to call. */
function change(values: number[], n: number, higherIsBetter: boolean) {
  const now = values.slice(-n), before = values.slice(-2 * n, -n);
  const spread = (v: number[]) => v.reduce((a, b) => a + (b - mean(v)) ** 2, 0) / (v.length - 1) / v.length;
  const z = (mean(now) - mean(before)) / Math.max(Math.sqrt(spread(now) + spread(before)), 1e-9);
  return { now: mean(now), before: mean(before), sign: Math.abs(z) < SURE ? 0 : z > 0 === higherIsBetter ? 1 : -1 };
}

/** From all games at this time control, whatever the period. */
function summary(all: Played[]) {
  const reviewed = all.filter((g) => g.accuracy !== null);
  const n = Math.min(LATELY, Math.floor(reviewed.length / 2));
  if (n < ENOUGH) {
    return [h('h2', {}, "It's too early to tell."), h('p', {}, `I can compare your play over time once ${2 * ENOUGH} of these games are reviewed. So far it's ${reviewed.length}.`)];
  }
  const accuracy = change(reviewed.map((g) => g.accuracy!), n, true);
  const blunders = change(reviewed.map((g) => g.blunders), n, false);
  const sum = accuracy.sign + blunders.sign;
  const title = sum > 0 ? "You're getting better!" : sum < 0 ? 'Your last games were harder going.' : "You're holding steady.";
  const line = `In your last ${n} games your accuracy was ${Math.round(accuracy.now)}%, with ${blunders.now.toFixed(1)} blunders a game. In the ${n} before, it was ${Math.round(accuracy.before)}%, with ${blunders.before.toFixed(1)}.`;
  const advice = sum < 0 ? 'That happens to everyone. Practice helps.' : sum === 0 ? "That's too close to call a change." : '';
  return [h('h2', {}, title), h('p', {}, line, advice && ` ${advice}`)];
}

function total(label: string, value: string, detail: string) {
  return h('div', {}, h('dt', {}, label), h('dd', {}, h('strong', {}, value), h('span', { className: 'muted' }, detail)));
}

function totals(list: Played[]) {
  const rated = list.filter((g) => g.rated);
  const reviewed = list.filter((g) => g.accuracy !== null);
  const won = list.filter((g) => g.points === 1).length;
  const out = [];
  if (rated.length) {
    const first = rated[0], last = rated[rated.length - 1];
    const best = rated.reduce((a, b) => (b.rating >= a.rating ? b : a));
    const moved = last.rating - first.rating;
    out.push(
      total('Rating', String(last.rating), rated.length < 2 ? formatDate(last.endTime) : `${moved > 0 ? `up ${moved}` : moved < 0 ? `down ${-moved}` : 'the same'} since ${formatDate(first.endTime)}`),
      total('Best rating', String(best.rating), formatDate(best.endTime)));
  }
  out.push(
    total('Average accuracy', reviewed.length ? `${Math.round(mean(reviewed.map((g) => g.accuracy!)))}%` : '–', plural(reviewed.length, 'reviewed game')),
    total('Games won', `${Math.round((100 * won) / list.length)}%`, `${won.toLocaleString()} of ${plural(list.length, 'game')}`));
  return out;
}

function table(months: Month[]) {
  const head = ['Month', 'Games', 'Won', 'Accuracy', 'Blunders', 'Rating'];
  return h('table', {}, h('thead', {}, h('tr', {}, ...head.map((t) => h('th', { scope: 'col' }, t)))),
    h('tbody', {}, ...months.filter((m) => m.games.length).reverse().map((m) => h('tr', {},
      h('th', { scope: 'row' }, monthName(m.at)), h('td', {}, m.games.length),
      h('td', {}, `${Math.round((100 * m.games.filter((g) => g.points === 1).length) / m.games.length)}%`),
      h('td', {}, m.accuracy === undefined ? '–' : `${Math.round(m.accuracy)}%`),
      h('td', {}, m.blunders === undefined ? '–' : m.blunders.toFixed(1)),
      h('td', {}, m.rating ?? '–')))));
}

/* --- page --- */

function show() {
  const all = games.filter((g) => g.timeClass === time.value);
  const from = period.value ? monthOf(new Date()) - Number(period.value) : 0;
  const list = all.filter((g) => monthOf(date(g)) >= from);
  $('#summary').replaceChildren(...summary(all));
  $('#figures').hidden = !list.length;
  $('#none').hidden = !!list.length;
  if (!list.length) return;

  const months = byMonth(list);
  const first = monthOf(months[0].at);
  $('#totals').replaceChildren(...totals(list));
  const rated = list.filter((g) => g.rated);
  const ratings = rated.map((g) => g.rating);
  const lowest = Math.min(...ratings), highest = Math.max(...ratings);
  chart($('#rating'), {
    kind: 'line', label: 'Rating after every rated game', months, format: String,
    marks: rated.length ? ticks(lowest === highest ? Math.max(0, lowest - 10) : lowest, lowest === highest ? highest + 10 : highest) : [],
    points: rated.map((g) => {
      const d = date(g);
      const days = new Date(d.getFullYear(), d.getMonth() + 1, 0).getDate();
      const result = g.points === 1 ? 'beat' : g.points ? 'drew with' : 'lost to';
      return { at: monthOf(d) - first + (d.getDate() - 1 + d.getHours() / 24) / days, value: g.rating, title: String(g.rating), note: `${formatDate(g.endTime)}, ${result} ${g.opponent}` };
    }),
  });
  const average = (key: 'accuracy' | 'blunders', words: (v: number) => string): Point[] => months.flatMap((m, i) => (m[key] === undefined ? []
    : [{ at: i + 0.5, value: m[key], title: words(m[key]), note: `${monthName(m.at)}, ${plural(m.reviewed.length, 'game')}`, few: m.reviewed.length < FEW }]));
  const accuracy = average('accuracy', (v) => `${Math.round(v)}%`);
  const blunders = average('blunders', (v) => `${v.toFixed(1)} per game`);
  chart($('#accuracy'), { kind: 'columns', label: 'Average accuracy by month', months, points: accuracy, marks: [0, 25, 50, 75, 100], format: (v) => `${Math.round(v)}%` });
  const most = ticks(0, Math.max(1, ...blunders.map((p) => p.value)));
  chart($('#blunders'), { kind: 'columns', label: 'Blunders per game by month', months, points: blunders, marks: most, format: (v) => (most.includes(v) ? String(v) : v.toFixed(1)) });
  $('#few').hidden = !accuracy.some((p) => p.few);
  $('#months').replaceChildren(table(months));
}

async function load() {
  try {
    const state = await api<State>('/state');
    if (!state.username) return location.replace('/games/');
    games = await api<Played[]>('/progress');
    $('#error').textContent = '';
  } catch (e) {
    $('#error').textContent = message(e);
    return;
  }
  const count = new Map<string, number>();
  for (const g of games) count.set(g.timeClass, (count.get(g.timeClass) ?? 0) + 1);
  // Ratings are kept per time control, so one is shown at a time: the most played first.
  const classes = [...count.keys()].sort((a, b) => count.get(b)! - count.get(a)!);
  const before = time.value;
  time.replaceChildren(...classes.map((c) => h('option', { value: c }, c[0].toUpperCase() + c.slice(1))));
  if (classes.includes(before)) time.value = before;
  time.hidden = classes.length < 2;
  $('#empty').hidden = !!games.length;
  $('#progress').hidden = !games.length;
  if (games.length) show();
}

filters.addEventListener('submit', (e) => e.preventDefault());
filters.addEventListener('change', show);
// A phone app comes back from the background showing old data.
document.addEventListener('visibilitychange', () => { if (!document.hidden) load(); });
load();
