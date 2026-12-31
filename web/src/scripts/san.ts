import { h } from './api';

export const pieces: Record<string, string> = { K: 'king', Q: 'queen', R: 'rook', B: 'bishop', N: 'knight' };

export interface Parts { piece: string; file: string; rank: string; takes: boolean; to: string; becomes: string; end: string }

/** Takes a written move apart. Castling has no parts. */
export function parse(san: string): Parts | undefined {
  const m = /^([KQRBN])?([a-h])?([1-8])?(x)?([a-h][1-8])(?:=([QRBN]))?([+#])?$/.exec(san);
  if (!m) return undefined;
  const [, piece = '', file = '', rank = '', x, to, becomes = '', end = ''] = m;
  return { piece, file, rank, takes: !!x, to, becomes, end };
}

/** Says a written move in words. */
export function speak(san: string): string {
  const end = san.endsWith('#') ? ', checkmate' : san.endsWith('+') ? ', check' : '';
  if (san.startsWith('O-O-O')) return `Castling long: the king goes two squares towards the farther rook, and the rook hops over it${end}`;
  if (san.startsWith('O-O')) return `Castling short: the king goes two squares towards the nearer rook, and the rook hops over it${end}`;
  const p = parse(san);
  if (!p) return san;
  const name = pieces[p.piece] ?? 'pawn';
  const from = p.file && p.rank ? ` from ${p.file}${p.rank}` : p.file ? ` from the ${p.file}-file` : p.rank ? ` from row ${p.rank}` : '';
  return `${name[0].toUpperCase()}${name.slice(1)}${from} ${p.takes ? 'takes on' : 'to'} ${p.to}${p.becomes ? `, and becomes a ${pieces[p.becomes]}` : ''}${end}`;
}

let tip: HTMLElement | undefined;

function explain(at: HTMLElement, san: string) {
  if (!tip) {
    tip = h('div', { className: 'tip', popover: 'auto' }); // closes itself on a tap elsewhere or Escape
    document.body.append(tip);
    addEventListener('scroll', () => tip!.hidePopover(), { passive: true, capture: true });
  }
  tip.replaceChildren(h('strong', {}, san), ` ${speak(san)}.`);
  tip.showPopover();
  const box = at.getBoundingClientRect();
  const { offsetWidth: width, offsetHeight: height } = tip;
  const below = box.bottom + 6 + height < innerHeight;
  tip.style.left = `${Math.max(8, Math.min(innerWidth - width - 8, box.left + box.width / 2 - width / 2))}px`;
  tip.style.top = `${below ? box.bottom + 6 : box.top - height - 6}px`;
}

/** A written move that says what it means when tapped. */
export function move(san: string) {
  const b: HTMLButtonElement = h('button', { type: 'button', className: 'san', title: speak(san), onclick: () => explain(b, san) }, san);
  return b;
}

// "e4" is usually a square in a sentence, and only a move in these places.
const written = /(?<![\w-])(?:(?:O-O(?:-O)?|[KQRBN][a-h]?[1-8]?x?[a-h][1-8]|[a-h]x[a-h][1-8](?:=[QRBN])?|[a-h][18]=[QRBN])[+#]?|(?<=^|After |Misses |Allows |mate in \d+ with )[a-h][1-8][+#]?)(?![\w-])/g;

/** Text in which the moves can be tapped. */
export function words(text: string): (Node | string)[] {
  const out: (Node | string)[] = [];
  let at = 0;
  for (const m of text.matchAll(written)) {
    out.push(text.slice(at, m.index), move(m[0]));
    at = m.index + m[0].length;
  }
  return [...out, text.slice(at)];
}
