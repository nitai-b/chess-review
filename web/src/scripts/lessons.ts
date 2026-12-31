import { Chess, type Color, type Square } from 'chess.js';
import { parse, pieces, speak } from './san';

export interface Source { id: number; opponent: string; endTime: number; pgn: string }
export interface Question { fen: string; san: string; uci: string; kind: string; ply: number; source: Source; full: boolean }
export type Owed = Record<string, number>;
interface Position { fen: string; turn: Color; pieces: number; ply: number; san: string }

/** The steps of the slider, as the number of pieces to leave on the board. */
export const sizes = [
  { pieces: 0, name: 'Almost empty' }, { pieces: 8, name: 'A few pieces' }, { pieces: 16, name: 'Half full' },
  { pieces: 24, name: 'Busy' }, { pieces: 32, name: 'Every piece' },
];

const quiet = (letter: string) => new RegExp(`^${letter}[a-h][1-8]$`);
const kinds: Record<string, RegExp> = {
  N: quiet('N'), B: quiet('B'), R: quiet('R'), Q: quiet('Q'), K: quiet('K'), P: quiet(''),
  takes: /^[KQRBN]x[a-h][1-8]$/, pawnTakes: /^[a-h]x[a-h][1-8]$/, check: /^[QRBN]?x?[a-h][1-8]\+$/, mate: /^[QRBN]?x?[a-h][1-8]#$/,
  castle: /^O-O(-O)?$/, promotes: /^[a-h][18]=[QRBN]$/, twins: /^[QRBN]([a-h]|[1-8]|[a-h][1-8])x?[a-h][1-8]$/,
};
// Neither can happen, or nearly so, while every piece is still there.
const needsRoom = ['promotes', 'mate'];

export const lessons: { name: string; kinds: string[] }[] = [
  { name: 'Squares', kinds: [] },
  { name: 'Pieces', kinds: ['N', 'B', 'R', 'Q', 'K', 'P'] },
  { name: 'Captures', kinds: ['takes', 'pawnTakes', 'check', 'mate'] },
  { name: 'Special moves', kinds: ['castle', 'promotes', 'twins'] },
  { name: 'Name the move', kinds: Object.keys(kinds) },
];

// For players without games, and for moves their games do not have.
const spare: Source[] = [
  '1. e4 e5 2. Nf3 d6 3. d4 Bg4 4. dxe5 Bxf3 5. Qxf3 dxe5 6. Bc4 Nf6 7. Qb3 Qe7 8. Nc3 c6 9. Bg5 b5 10. Nxb5 cxb5 11. Bxb5+ Nbd7 12. O-O-O Rd8 13. Rxd7 Rxd7 14. Rd1 Qe6 15. Bxd7+ Nxd7 16. Qb8+ Nxb8 17. Rd8# 1-0',
  '1. e4 e5 2. Nf3 Nc6 3. Bc4 Bc5 4. d3 Nf6 5. O-O d6 6. c3 O-O 7. Nbd2 a6 8. Bb3 Ba7 9. h3 h6 10. Re1 Re8 11. Nf1 Be6 *',
  '1. d4 d5 2. c4 e6 3. Nc3 Nf6 4. Bg5 Be7 5. e3 O-O 6. Nf3 Nbd7 7. Rc1 c6 8. Bd3 a6 9. O-O Re8 10. Qc2 h6 11. Bh4 Nf8 12. Rfd1 N6d7 *',
].map((pgn) => ({ id: 0, opponent: '', endTime: 0, pgn }));

const pick = <T>(all: T[]): T | undefined => all[Math.floor(Math.random() * all.length)];

function weighted<T>(all: T[], weight: (item: T) => number): T {
  let at = Math.random() * all.reduce((sum, item) => sum + weight(item), 0);
  return all.find((item) => (at -= weight(item)) < 0) ?? all[all.length - 1];
}

function shuffle<T>(all: T[]): T[] {
  for (let i = all.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [all[i], all[j]] = [all[j], all[i]];
  }
  return all;
}

const count = (fen: string) => fen.split(' ')[0].replace(/[^a-z]/gi, '').length;
const other = (c: Color): Color => (c === 'w' ? 'b' : 'w');
const occupied = (chess: Chess) => chess.board().flat().filter((p) => p !== null);

const played = new Map<Source, Position[]>();
function positions(source: Source): Position[] {
  let all = played.get(source);
  if (!all) {
    const chess = new Chess();
    try { chess.loadPgn(source.pgn); } catch {} // a game that can't be read gives no positions
    all = chess.history({ verbose: true }).map((m, ply) => ({ fen: m.before, turn: m.color, pieces: count(m.before), ply, san: m.san }));
    played.set(source, all);
  }
  return all;
}

/** Takes random pieces off until `size` are left, as long as `keep` agrees. */
function thin(fen: string, size: number, keep: (chess: Chess) => boolean): string {
  let left = count(fen);
  for (const { square, type } of shuffle(occupied(new Chess(fen)))) {
    if (left <= size) break;
    if (type === 'k') continue;
    const chess = new Chess(fen);
    chess.remove(square);
    if (!keep(chess)) continue;
    fen = chess.fen();
    left--;
  }
  return fen;
}

/** Puts one of the mover's pawns a step from the end, with a free way. */
function plant(p: Position): string | undefined {
  const chess = new Chess(p.fen);
  const pawn = pick(occupied(chess).filter((x) => x.type === 'p' && x.color === p.turn));
  const file = pick([...'abcdefgh'])!;
  const [from, to] = (p.turn === 'w' ? [`${file}7`, `${file}8`] : [`${file}2`, `${file}1`]) as Square[];
  if (!pawn || [from, to].some((s) => chess.get(s)?.type === 'k')) return undefined;
  for (const s of [pawn.square, from, to]) chess.remove(s);
  chess.put({ type: 'p', color: p.turn }, from);
  return playable(chess) && !chess.inCheck() ? chess.fen() : undefined;
}

const playable = (chess: Chess) => !chess.isAttacked(chess.findPiece({ type: 'k', color: other(chess.turn()) })[0], chess.turn());

function search(kind: string, sources: Source[], side: Color, size: number, owed: Owed): Question | undefined {
  const full = size === 32;
  for (let i = 0; i < 120; i++) {
    const source = pick(sources);
    if (!source) return undefined;
    const all = positions(source);
    const p = pick(all.filter((x) => x.turn === side && (full ? x.pieces === 32 : i >= 60 || x.pieces >= size) && (kind !== 'mate' || x.ply >= all.length - 2)));
    const fen = p && (kind === 'promotes' ? plant(p) : p.fen);
    if (!p || !fen) continue;
    const before = new Chess(fen);
    const sans = before.moves().filter((s) => kinds[kind].test(s));
    if (!sans.length) continue;
    // What was really played makes more sense than most legal moves.
    const san = weighted(sans, (s) => (1 + (owed[s.replace(/[+#]|=./g, '').slice(-2)] ?? 0)) * (s === p.san ? 4 : 1));
    const checked = before.inCheck();
    const uci = before.move(san).lan;
    const same = (chess: Chess) => playable(chess) && chess.inCheck() === checked && chess.moves().includes(san) && chess.move(san).lan === uci && !!chess.undo();
    return { fen: thin(fen, size, same), san, uci, kind, ply: p.ply, source, full: count(fen) === count(p.fen) && p.pieces <= size };
  }
  return undefined;
}

/** A move to find or to name, of a kind that fits the lesson. */
export function question(lesson: number, sources: Source[], side: Color, size: number, owed: Owed, last?: Question): Question {
  let left = lessons[lesson].kinds.filter((k) => size < 32 || !needsRoom.includes(k));
  while (left.length) {
    const kind = weighted(left, (k) => 1 + (owed[k] ?? 0));
    for (const from of [sources, spare]) {
      const q = search(kind, from, side, size, owed);
      if (q && (q.fen !== last?.fen || q.san !== last.san)) return q;
    }
    left = left.filter((k) => k !== kind);
  }
  return search('P', spare, side, size, owed)!;
}

const all = [...'abcdefgh'].flatMap((f) => [...'12345678'].map((r) => f + r)) as Square[];

/** A square to find, and the pieces that stand around. */
export function square(sources: Source[], side: Color, size: number, owed: Owed, last?: string): { fen: string; target: Square } {
  const target = weighted(all, (s) => (s === last ? 0 : 1 + 6 * (owed[s] ?? 0)));
  if (!size) return { fen: '8/8/8/8/8/8/8/8 w - - 0 1', target };
  const from = shuffle([...sources]).concat(spare).flatMap((s, i) => (i < 4 || !s.id ? positions(s) : []));
  const p = pick(from.filter((x) => x.turn === side && (size === 32 ? x.pieces === 32 : x.pieces >= size)))!;
  return { fen: thin(p.fen, size, () => true), target };
}

/** Four ways to write a move, one of them right. */
export function options(q: Question): string[] {
  const right = q.san;
  const first: string[] = []; // the mistakes this kind of move invites
  const more: string[] = [];
  const p = parse(right);
  if (!p) {
    first.push(right === 'O-O' ? 'O-O-O' : 'O-O', `K${q.uci.slice(2, 4)}`);
    more.push(`R${right === 'O-O' ? 'f' : 'd'}${q.uci[3]}`, `K${q.uci.slice(0, 2)}`);
  } else {
    const { piece, file, rank, takes, to, becomes, end } = p;
    const write = (x: Partial<typeof p>) => {
      const m = { ...p, ...x };
      return `${m.piece}${m.file}${m.rank}${m.takes ? 'x' : ''}${m.to}${m.becomes ? `=${m.becomes}` : ''}${end}`;
    };
    const f = to.charCodeAt(0) - 97;
    const r = Number(to[1]) - 1;
    const at = (x: number, y: number) => String.fromCharCode(97 + x) + (y + 1);
    if (piece) first.push(write({ piece: { K: 'N', N: 'K', B: 'R', R: 'B', Q: 'K' }[piece] }));
    if (!piece && !becomes) first.push(`P${write({ file: '' })}`);
    if (takes && piece) first.push(write({ takes: false }));
    if (!takes && piece) more.push(write({ takes: true }));
    if (piece && (file || rank)) first.push(write({ file: '', rank: '' }), write({ file: file && at(f, r)[0] !== file ? to[0] : 'h', rank: '' }));
    if (becomes) for (const b of 'QRBN') first.push(write({ becomes: b }));
    else {
      // The square it came from, the one seen from the other side, and the neighbours.
      more.push(write({ to: q.uci.slice(0, 2) }), write({ to: at(7 - f, 7 - r) }), write({ to: at(f ? f - 1 : 1, r) }), write({ to: at(f, r ? r - 1 : 1) }));
    }
  }
  const wrong = [...new Set([...shuffle(first).slice(0, 2), ...shuffle(more), ...first])].filter((s) => s !== right);
  return shuffle([right, ...wrong.slice(0, 3)]);
}

/** Why a move is not written like that. */
export function whyNot(q: Question, chosen: string): string {
  const right = parse(q.san);
  if (chosen.startsWith('P')) return "Pawns don't get a letter. A move without one is always a pawn move.";
  const p = parse(chosen);
  if (!right) return p?.piece === 'K' ? "The king and the rook moved together. That's castling, and it has its own sign." : p ? 'Two pieces moved here, not just the rook.' : 'That is castling the other way. O-O is towards the nearer rook, O-O-O towards the farther one.';
  if (!p) return `That means castling.`;
  if (p.piece !== right.piece) return `${p.piece} is the ${pieces[p.piece]}. Look again at which piece moved.`;
  if (p.becomes !== right.becomes) return `That pawn would become a ${pieces[p.becomes]}. Look at what it turned into.`;
  if (p.to !== right.to) return p.to === q.uci.slice(0, 2) ? `${p.to} is where it came from. You write where it ends up.` : `That one ends on ${p.to}. Look again at where it landed.`;
  if (p.takes !== right.takes) return right.takes ? 'Something was taken there, so it needs an x.' : 'Nothing was taken, so there is no x.';
  if (!p.file && !p.rank) return `Two ${pieces[right.piece]}s could go to ${right.to}. It has to say which one.`;
  return `That says: ${speak(chosen).toLowerCase()}. Look at where it came from.`;
}
