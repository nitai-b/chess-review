import { Chessground } from '@lichess-org/chessground';
import type { DrawShape } from '@lichess-org/chessground/draw';
import type { Key } from '@lichess-org/chessground/types';
import { Chess } from 'chess.js';
import { classes, h, type Idea, type Move } from './api';

export interface Step { san: string; uci: string; fen: string }

export const squares = (uci: string) => [uci.slice(0, 2), uci.slice(2, 4)] as [Key, Key];

export function createBoard(el: HTMLElement, onMove: (from: Key, to: Key) => void) {
  return Chessground(el, {
    animation: { duration: 180 },
    movable: { free: false, showDests: true, events: { after: onMove } },
    premovable: { enabled: false },
    drawable: { brushes: {
      green: { key: 'g', color: '#2f7d3b', opacity: 1, lineWidth: 11 },
      red: { key: 'r', color: '#b3261e', opacity: 1, lineWidth: 11 },
      blue: { key: 'b', color: '#003088', opacity: 1, lineWidth: 10 },
      yellow: { key: 'y', color: '#e68f00', opacity: 1, lineWidth: 10 },
    } },
  });
}

/** Marks a move with its verdict, the better move and how it is punished. */
export function moveShapes(m: Move): DrawShape[] {
  const shapes: DrawShape[] = [];
  for (const [idea, brush] of [[m.better, 'green'], [m.threat, 'red']] as const) {
    if (!idea) continue;
    const [orig, dest] = squares(idea.uci);
    shapes.push({ orig, dest, brush });
  }
  const color = getComputedStyle(document.documentElement).getPropertyValue(`--${m.class}`).trim();
  shapes.push({ orig: squares(m.uci)[1], label: { text: classes[m.class].glyph, fill: color } });
  return shapes;
}

/** Legal moves in the form the board wants. */
export function destinations(chess: Chess) {
  const out = new Map<Key, Key[]>();
  for (const m of chess.moves({ verbose: true })) out.set(m.from, [...(out.get(m.from) ?? []), m.to]);
  return out;
}

/** The positions reached by playing moves from a position. */
export function playOut(fen: string, san: string[]): Step[] {
  const chess = new Chess(fen);
  return san.map((move) => {
    const m = chess.move(move);
    return { san: m.san, uci: m.lan, fen: chess.fen() };
  });
}

/** An explained line whose moves can be clicked; `show` gets how many to play. */
export function ideaView(title: string, idea: Idea, color: 'red' | 'green', show: (count: number) => void, current = 0) {
  return h('section', { className: 'idea' },
    h('h3', {}, h('i', { className: color }), title),
    h('p', {}, idea.text),
    h('div', { className: 'pv' }, ...idea.san.map((san, i) => {
      const b = h('button', { onclick: () => show(i + 1) }, san);
      if (i + 1 === current) b.setAttribute('aria-current', 'true');
      return b;
    })));
}
