import { $, classes, type Class, type Review } from './api';

const NS = 'http://www.w3.org/2000/svg';
const HEIGHT = 104;
const marked: Class[] = ['brilliant', 'great', 'inaccuracy', 'mistake', 'miss', 'blunder'];

function svg(tag: string, attrs: Record<string, string | number>) {
  const el = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, String(v));
  return el;
}

/** Draws White's win chance per position. White's share fills from the bottom. */
export function createGraph(review: Review, go: (ply: number) => void) {
  const figure = $('#graph');
  const plot = $('#graph .plot');
  const root = $<SVGSVGElement>('#graph svg');
  const tip = $('#tip');
  const last = review.positions.length - 1;
  let width = 0;
  let current = 0;
  let now: SVGElement;
  let hover: SVGElement;

  const x = (ply: number) => 6 + (ply / Math.max(1, last)) * (width - 12);
  const y = (win: number) => 5 + (1 - win) * (HEIGHT - 10);
  const place = (line: SVGElement, ply: number) => {
    line.setAttribute('x1', String(x(ply)));
    line.setAttribute('x2', String(x(ply)));
  };

  function draw() {
    width = plot.clientWidth;
    if (!width) return;
    root.setAttribute('viewBox', `0 0 ${width} ${HEIGHT}`);
    const pts = review.positions.map((p, i) => `L${x(i).toFixed(1)} ${y(p.win).toFixed(1)}`);
    const start = y(review.positions[0].win).toFixed(1);
    const end = y(review.positions[last].win).toFixed(1);
    now = svg('line', { class: 'now', y1: 0, y2: HEIGHT });
    hover = svg('line', { class: 'hover', y1: 0, y2: HEIGHT, visibility: 'hidden' });
    place(now, current);
    root.replaceChildren(
      svg('path', { class: 'area', d: `M0 ${HEIGHT}L0 ${start}${pts.join('')}L${width} ${end}L${width} ${HEIGHT}Z` }),
      svg('line', { class: 'half', x1: 0, x2: width, y1: HEIGHT / 2, y2: HEIGHT / 2 }),
      hover, now,
      ...review.moves.flatMap((m, i) => marked.includes(m.class)
        ? [svg('circle', { cx: x(i + 1), cy: y(review.positions[i + 1].win), r: 5, style: `fill: var(--${m.class})` })] : []));
  }

  const plyAt = (e: PointerEvent | MouseEvent) => {
    const box = root.getBoundingClientRect();
    return Math.min(last, Math.max(0, Math.round(((e.clientX - box.left - 6) / (box.width - 12)) * last)));
  };

  root.addEventListener('pointermove', (e) => {
    const ply = plyAt(e);
    const p = review.positions[ply];
    const m = review.moves[ply - 1];
    place(hover, ply);
    hover.setAttribute('visibility', 'visible');
    const score = document.createElement('strong');
    score.textContent = `${Math.round(p.win * 100)}% for White`;
    tip.replaceChildren(score, m ? `, ${m.number}${m.color === 'white' ? '.' : '…'} ${m.san}, ${classes[m.class].label.toLowerCase()}` : ', start');
    tip.hidden = false;
    tip.style.left = `${plot.offsetLeft + Math.min(width - tip.offsetWidth, Math.max(0, x(ply) - tip.offsetWidth / 2))}px`;
  });
  root.addEventListener('pointerleave', () => {
    tip.hidden = true;
    hover.setAttribute('visibility', 'hidden');
  });
  root.addEventListener('click', (e) => go(plyAt(e)));

  figure.hidden = false;
  new ResizeObserver(draw).observe(plot);
  draw();
  return (ply: number) => {
    current = ply;
    if (now) place(now, ply);
  };
}
