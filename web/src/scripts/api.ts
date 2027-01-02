export type Class =
  | 'brilliant' | 'great' | 'best' | 'excellent' | 'good' | 'book' | 'forced'
  | 'inaccuracy' | 'mistake' | 'miss' | 'blunder';

export interface Score { cp: number; mate?: number }
export interface Line { score: Score; depth: number; uci: string; san: string[] }
export interface Position { fen: string; score: Score; win: number; lines: Line[] }
export interface Move {
  san: string; uci: string; color: 'white' | 'black'; number: number; class: Class;
  loss: number; accuracy: number; clock?: number; spent?: number;
  note: string; cause?: string; threat?: Idea; better?: Idea;
}
/** A line worth seeing, from the position `fen`. */
export interface Idea { text: string; fen: string; san: string[]; uci: string }
export interface Side { accuracy: number; counts: Partial<Record<Class, number>> }
export interface Review {
  engine: string; nodes: number; opening: { eco: string; name: string } | null;
  positions: Position[]; moves: Move[]; white: Side; black: Side;
}
export interface Player { name: string; rating: number; accuracy: number | null; chesscom: number | null }
export interface Game {
  id: number; url: string; endTime: number; rated: boolean; timeClass: string; timeControl: string;
  white: Player; black: Player; outcome: '1-0' | '0-1' | '1/2-1/2'; reason: string; opening: string;
  pgn?: string; review?: Review;
}
export interface Job { gameId: number; state: 'queued' | 'running' | 'failed'; done: number; total: number; error?: string; auto: boolean }
export interface State {
  username: string;
  sync: { running: boolean; done: number; total: number; added: number; error?: string; at?: number; older?: number };
  history: number; // months, or 0 for everything
  jobs: Job[];
  auto: { on: boolean; perHour: number; cores: number; maxCores: number; left: number; busy: boolean };
  engineError: string;
}

export interface Group { key: string; moves: number; slips: number }
export interface Conversion { games: number; good: number }
export interface Opening {
  name: string; color: 'white' | 'black'; games: number; wins: number; draws: number; losses: number;
  score: number; accuracy: number | null; reviewed: number;
}
export interface Moment {
  gameId: number; ply: number; number: number; color: 'white' | 'black'; san: string; class: Class;
  note: string; loss: number; opponent: string; endTime: number;
}
export interface Report {
  games: number; wins: number; draws: number; losses: number; reviewed: number; accuracy: number | null;
  moves: number; slips: number; winning: Conversion; losing: Conversion; minGames: number; openings: Opening[];
  phase: Group[]; clock: Group[]; situation: Group[]; piece: Group[];
  causes: { key: string; count: number }[]; worst: Moment[];
}

/** One game on the Progress page. Accuracy and blunders need a review. */
export interface Played {
  id: number; endTime: number; timeClass: string; rated: boolean; rating: number; opponent: string;
  points: number; accuracy: number | null; blunders: number;
}

/** What the background reviews are up to, or '' when there is nothing to say. */
export function autoStatus({ auto, engineError }: State): string {
  if (engineError || !auto.left) return '';
  const games = `${auto.left.toLocaleString()} ${auto.left === 1 ? 'game' : 'games'}`;
  if (!auto.on) return `Background reviews are off. ${games} not reviewed yet.`;
  if (auto.busy) return `${games} left to review. Waiting until your computer is less busy.`;
  if (!auto.perHour) return `Reviewing your older games, ${games} to go.`;
  const hours = auto.left / auto.perHour;
  const time = hours < 1.5 ? 'an hour' : hours < 36 ? `${Math.round(hours)} hours` : `${Math.round(hours / 24)} days`;
  return `Reviewing up to ${auto.perHour} older games an hour, ${games} to go. That takes about ${time}.`;
}

/** How the player stands, in the words the server uses too. `win` is White's chance. */
export function standing(win: number, you?: 'white' | 'black'): { text: string; tone: 'up' | 'down' | '' } {
  const mine = you === 'black' ? 1 - win : win;
  const word = mine >= 0.9 ? 'winning' : mine >= 0.7 ? 'clearly better' : mine >= 0.57 ? 'slightly better'
    : mine > 0.43 ? '' : mine > 0.3 ? 'slightly worse' : mine > 0.1 ? 'clearly worse' : 'losing';
  if (!word) return { text: 'About level', tone: '' };
  return { text: `${you ? 'You are' : 'White is'} ${word}`, tone: mine > 0.5 ? 'up' : 'down' };
}

export interface Today { done: number; goal: number; streak: number }

/** The day's practice as dots, filled as far as it got. */
export function dots({ done, goal }: Today) {
  const el = h('div', { className: 'dots' }, ...Array.from({ length: goal }, (_, i) => h('i', { className: i < done ? 'on' : '' })));
  el.setAttribute('role', 'img');
  el.setAttribute('aria-label', `${done} of ${goal} done today`);
  return el;
}

/** What went wrong in a slip, as the server names it. */
export const causes: Record<string, string> = {
  'hangs-piece': 'Left a piece hanging', 'loses-material': 'Lost material', 'misses-material': 'Missed material',
  'allows-tactic': 'Allowed a tactic', 'misses-tactic': 'Missed a tactic', 'allows-mate': 'Allowed mate',
  'misses-mate': 'Missed mate', positional: 'Weaker position',
};

/** Glyph and wording for each verdict, best first. */
export const classes: Record<Class, { glyph: string; label: string; phrase: string }> = {
  brilliant: { glyph: '!!', label: 'Brilliant', phrase: 'is brilliant' },
  great: { glyph: '!', label: 'Great', phrase: 'is a great move' },
  best: { glyph: '★', label: 'Best', phrase: 'is best' },
  excellent: { glyph: '✓', label: 'Excellent', phrase: 'is excellent' },
  good: { glyph: '•', label: 'Good', phrase: 'is good' },
  book: { glyph: 'B', label: 'Book', phrase: 'is a book move' },
  forced: { glyph: '→', label: 'Forced', phrase: 'is forced' },
  inaccuracy: { glyph: '?!', label: 'Inaccuracy', phrase: 'is an inaccuracy' },
  mistake: { glyph: '?', label: 'Mistake', phrase: 'is a mistake' },
  miss: { glyph: '✕', label: 'Miss', phrase: 'is a miss' },
  blunder: { glyph: '??', label: 'Blunder', phrase: 'is a blunder' },
};

export async function api<T>(path: string, init: { method?: string; body?: unknown; signal?: AbortSignal } = {}): Promise<T> {
  let res: Response;
  const raw = init.body instanceof Blob ? init.body : undefined;
  try {
    res = await fetch('/api' + path, {
      method: init.method ?? 'GET',
      body: raw ?? (init.body === undefined ? undefined : JSON.stringify(init.body)),
      headers: init.body === undefined ? {} : { 'Content-Type': raw ? 'application/zip' : 'application/json' },
      signal: init.signal,
    });
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') throw e;
    throw new Error('The chess-review server is not answering. Is it running?');
  }
  const text = await res.text();
  let data: any;
  try {
    data = text ? JSON.parse(text) : undefined;
  } catch {
    throw new Error(`Unexpected answer from the server (${res.status}).`);
  }
  if (!res.ok) throw new Error(data?.error ?? `The server answered ${res.status}.`);
  return data as T;
}

export const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

export function $<T extends Element = HTMLElement>(selector: string): T {
  const el = document.querySelector<T>(selector);
  if (!el) throw new Error(`Missing element ${selector}`);
  return el;
}

type Child = Node | string | number | null | undefined | false;

/** Creates an element. Text is always inserted as text, never as HTML. */
export function h<K extends keyof HTMLElementTagNameMap>(
  tag: K, props: Partial<Omit<HTMLElementTagNameMap[K], 'style'>> & { style?: string } = {}, ...children: Child[]
): HTMLElementTagNameMap[K] {
  const el = document.createElement(tag);
  const { style, ...rest } = props;
  if (style) el.setAttribute('style', style);
  Object.assign(el, rest);
  for (const c of children) if (c !== null && c !== undefined && c !== false) el.append(typeof c === 'number' ? String(c) : c);
  return el;
}

export function mark(c: Class) {
  const el = h('span', { className: 'mark', style: `--c: var(--${c})`, title: classes[c].label }, classes[c].glyph);
  el.setAttribute('aria-label', classes[c].label);
  el.setAttribute('role', 'img');
  return el;
}

export function formatScore(s: Score, win?: number): string {
  if (s.mate !== undefined) return s.mate === 0 ? '#' : `${s.mate < 0 || win === 0 ? '−' : ''}M${Math.abs(s.mate)}`;
  const v = s.cp / 100;
  return `${v > 0 ? '+' : v < 0 ? '−' : ''}${Math.abs(v).toFixed(Math.abs(v) >= 10 ? 1 : 2)}`;
}

export function formatTimeControl(tc: string): string {
  if (!tc) return 'No clock';
  if (tc.includes('/')) {
    const days = Number(tc.split('/')[1]) / 86400;
    return `${days} ${days === 1 ? 'day' : 'days'}`;
  }
  const [base, inc] = tc.split('+').map(Number);
  const minutes = base >= 60 ? `${+(base / 60).toFixed(1)}` : `${base}s`;
  if (inc) return `${minutes}+${inc}`;
  return base >= 60 ? `${minutes} min` : minutes;
}

export const formatDate = (unix: number) =>
  new Date(unix * 1000).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' });

const reasons: Record<string, string> = {
  checkmated: 'checkmate', resigned: 'resignation', timeout: 'time', abandoned: 'abandonment', agreed: 'agreement',
  repetition: 'repetition', stalemate: 'stalemate', insufficient: 'insufficient material', '50move': 'the 50-move rule',
  timevsinsufficient: 'time against insufficient material',
};
export const formatReason = (r: string) => reasons[r] ?? r;

export const isUser = (p: Player, username: string) => p.name.toLowerCase() === username.toLowerCase();
