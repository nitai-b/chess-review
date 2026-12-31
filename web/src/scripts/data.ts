import { $, api, h, message } from './api';

interface Counts { games: number; reviews: number; puzzles: number; chats: number }
interface Report { username: string; exportedAt: number; counts: Counts; added: Counts; skipped: number }

const save = $<HTMLButtonElement>('#export');
const pick = $<HTMLButtonElement>('#import');
const input = $<HTMLInputElement>('#import-file');
const status = $('#data-status');
const error = $('#data-error');

/** Runs one step at a time, saying what goes on and what went wrong. */
async function step(doing: string, work: () => Promise<(Node | string)[]>) {
  save.disabled = pick.disabled = true;
  error.textContent = '';
  status.replaceChildren(h('p', {}, doing));
  try {
    status.replaceChildren(...await work());
  } catch (e) {
    status.replaceChildren();
    error.textContent = message(e);
  }
  save.disabled = pick.disabled = false;
}

save.addEventListener('click', () => step('Saving your data…', async () => {
  const res = await fetch('/api/export').catch(() => { throw new Error('The chess-review server is not answering. Is it running?'); });
  if (!res.ok) throw new Error((await res.json().catch(() => null))?.error ?? `The server answered ${res.status}.`);
  const name = /filename="([^"]+)"/.exec(res.headers.get('Content-Disposition') ?? '')?.[1] ?? 'chess-review.zip';
  const url = URL.createObjectURL(await res.blob());
  h('a', { href: url, download: name }).click();
  setTimeout(() => URL.revokeObjectURL(url), 60_000);
  const skipped = Number(res.headers.get('X-Skipped'));
  return [h('p', {}, `Saved as ${name}.`, skipped ? ` Left out ${skipped} damaged ${skipped === 1 ? 'game' : 'games'}.` : '')];
}));

pick.addEventListener('click', () => input.click());
input.addEventListener('change', () => {
  const file = input.files?.[0];
  input.value = ''; // so the same file can be picked again
  if (file) step('Checking the file…', async () => offer(file, await api<Report>('/import', { method: 'POST', body: file })));
});

const amounts = (c: Counts) => ([['games', 'game'], ['reviews', 'review'], ['puzzles', 'practised puzzle'], ['chats', 'chat']] as const)
  .filter(([key]) => c[key]).map(([key, one]) => `${c[key].toLocaleString()} ${one}${c[key] === 1 ? '' : 's'}`);

function offer(file: File, r: Report): (Node | string)[] {
  const made = new Date(r.exportedAt * 1000).toLocaleDateString(undefined, { dateStyle: 'long' });
  const found = h('p', {}, h('strong', {}, 'The file is fine.'), ` It is a copy${r.username ? ` of ${r.username}'s data` : ''} from ${made}, with ${amounts(r.counts).join(', ') || 'no games'}.`);
  const fresh = amounts(r.added);
  const cancel = h('button', { onclick: () => status.replaceChildren() }, 'Cancel');
  const add = h('button', { className: 'primary', onclick: () => step('Importing…', async () => {
    const done = await api<Report>('/import?save=1', { method: 'POST', body: file });
    const added = amounts(done.added);
    return [
      h('p', {}, h('strong', {}, 'Imported.'), added.length ? ` Added ${added.join(', ')}.` : ' Your games were already here.'),
      h('div', { className: 'row' }, h('button', { onclick: () => location.reload() }, 'Show my games')),
    ];
  }) }, 'Import');
  return [found,
    fresh.length ? h('p', {}, 'New or further along than here:') : h('p', {}, 'All of its games, reviews, puzzles and chats are already here. Importing would only add settings and daily counts that are missing.'),
    ...(fresh.length ? [h('ul', {}, ...fresh.map((t) => h('li', {}, t)))] : []),
    h('div', { className: 'row' }, add, cancel)];
}
