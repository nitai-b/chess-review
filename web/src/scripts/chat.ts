import { $, api, h, message, type Idea, type Move } from './api';
import { playOut } from './board';
import { words } from './san';

interface Message { role: 'player' | 'coach'; text: string; ply: number }
interface Chat { coaches: { id: string; name: string }[]; with: string; messages: Message[]; pending?: string }
interface Event { delta?: string; checking?: boolean; answer?: string; error?: string }

interface Board {
  where: () => { ply: number; line: string[] };
  show: (idea: Idea, from: number) => void;
  fen: (ply: number) => string | undefined;
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

/** The conversation about one game. */
export function createChat(id: number, board: Board) {
  const list = $('#messages');
  const form = $<HTMLFormElement>('#chat-form');
  const input = $<HTMLTextAreaElement>('#chat-text');
  const send = $<HTMLButtonElement>('#chat-send');
  const error = $('#chat-error');
  const path = `/games/${id}/chat`;
  let busy = false;
  let stopped = false; // by the user, so not an error
  let about: Move | undefined;
  let who = ''; // the coach to ask; the server remembers it once asked

  /** A line the coach wrote as [[ply: moves]], as a button that plays it. */
  function line(ply: number, moves: string): Node {
    const san = moves.replace(/\d+\.+/g, ' ').trim().split(/\s+/);
    // The count is easy to get wrong by one, and a move is rarely legal in both.
    for (const from of [ply, ply - 1, ply + 1]) {
      const fen = board.fen(from);
      if (!fen) continue;
      try {
        const steps = playOut(fen, san);
        const idea: Idea = { text: 'The line from your chat.', fen, san: steps.map((s) => s.san), uci: steps[0].uci };
        return h('button', { type: 'button', onclick: () => board.show(idea, from) }, `▶ ${idea.san.join(' ')}`);
      } catch {} // not legal from there
    }
    return document.createTextNode(moves.trim());
  }

  function fill(el: HTMLElement, text: string) {
    const shown = text.replace(/\*\*/g, '').replace(/\[\[?[^\]]*\]?$/, ''); // hide a line that is still being written
    const parts: (Node | string)[] = [];
    let at = 0;
    for (const m of shown.matchAll(/\[\[\s*(\d+)\s*:([^\]]+)\]\]/g)) {
      parts.push(...words(shown.slice(at, m.index)), line(Number(m[1]), m[2]));
      at = m.index + m[0].length;
    }
    el.replaceChildren(...parts, ...words(shown.slice(at)));
  }

  function add(role: Message['role'], text: string) {
    const el = h('div', { className: `message ${role}` });
    if (role === 'coach') fill(el, text);
    else el.textContent = text;
    list.append(el);
    list.scrollTop = list.scrollHeight;
    return el;
  }

  function waiting(on: boolean) {
    busy = on;
    send.disabled = on;
    $('#chat-clear').textContent = on ? 'Stop and delete' : 'Delete chat';
    $('#chat-clear').hidden = !on && !list.children.length;
    suggest(about);
  }

  function suggest(move: Move | undefined) {
    about = move;
    const ideas = busy ? [] : [
      ...(move ? [`Why is ${move.san} ${['mistake', 'miss', 'blunder', 'inaccuracy'].includes(move.class) ? 'bad' : 'good'}?`, 'What should I be thinking about here?'] : []),
      ...(list.children.length ? [] : ['What should I learn from this game?']),
    ];
    $('#suggestions').replaceChildren(...ideas.map((text) => h('button', { type: 'button', onclick: () => ask(text) }, text)));
  }

  async function ask(text: string) {
    if (busy || !text) return;
    error.textContent = '';
    const mine = add('player', text);
    const el = add('coach', '');
    const wait = (words: string) => { el.textContent = words; el.classList.add('waiting'); };
    wait('Thinking…');
    waiting(true);
    let soFar = '';
    let done = false;
    stopped = false;
    try {
      const res = await fetch(`/api${path}`, {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ text, with: who, ...board.where() }),
      });
      if (!res.ok || !res.body) throw new Error((await res.json().catch(() => undefined))?.error ?? `The server answered ${res.status}.`);
      const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
      for (let rest = ''; ;) {
        const { value, done: end } = await reader.read();
        if (end) break;
        const lines = (rest + value).split('\n');
        rest = lines.pop()!;
        for (const l of lines) {
          const e = JSON.parse(l) as Event;
          if (e.error) throw new Refused(e.error);
          if (e.checking) { soFar = ''; wait('Checking that on the board…'); }
          if (e.answer) done = true;
          if (e.delta || e.answer) {
            const following = list.scrollTop + list.clientHeight > list.scrollHeight - 40;
            soFar = e.answer ?? soFar + e.delta;
            el.classList.remove('waiting');
            fill(el, soFar);
            if (following) list.scrollTop = list.scrollHeight;
          }
        }
      }
      if (!done) throw new TypeError('The connection was lost.');
    } catch (e) {
      // The server keeps working when only the connection broke.
      if (e instanceof TypeError || e instanceof DOMException) return load();
      mine.remove();
      el.remove();
      if (!stopped) error.textContent = message(e);
      if (!input.value) input.value = text;
    }
    waiting(false);
  }

  /** Names who answers, as a menu when there is a choice. */
  function choose({ coaches, with: last }: Chat) {
    if (!coaches.some((c) => c.id === who)) who = last;
    const menu = h('select', { onchange: () => { who = menu.value; } }, ...coaches.map((c) => h('option', { value: c.id }, c.name)));
    menu.setAttribute('aria-label', 'Who answers');
    menu.value = who;
    $('#chat-with').replaceChildren(coaches.length > 1 ? menu : coaches[0]?.name ?? '');
  }

  /** Shows the stored conversation, waiting for an answer still on its way. */
  async function load() {
    try {
      for (;;) {
        const chat = await api<Chat>(path);
        $('#chat').hidden = false;
        $('#chat-on').hidden = !chat.coaches.length;
        $('#chat-off').hidden = !!chat.coaches.length;
        choose(chat);
        list.replaceChildren();
        for (const m of chat.messages) add(m.role, m.text);
        if (chat.pending) {
          add('player', chat.pending);
          add('coach', 'Thinking…').classList.add('waiting');
        }
        waiting(!!chat.pending);
        if (!chat.pending) return;
        await sleep(2000);
      }
    } catch (e) {
      error.textContent = message(e);
      waiting(false);
    }
  }

  form.addEventListener('submit', (e) => {
    e.preventDefault();
    const text = input.value.trim();
    if (busy || !text) return;
    input.value = '';
    ask(text);
  });
  input.addEventListener('keydown', (e) => {
    if (e.key !== 'Enter' || e.shiftKey || e.isComposing) return;
    e.preventDefault();
    form.requestSubmit();
  });
  $('#chat-clear').addEventListener('click', async () => {
    if (!busy && !confirm('Delete this chat? This cannot be undone.')) return;
    stopped = busy;
    try {
      await api(path, { method: 'DELETE' });
      if (!busy) await load();
      else list.replaceChildren();
    } catch (e) {
      error.textContent = message(e);
    }
  });

  load();
  return { suggest };
}

/** The server turned the question down, as opposed to a lost connection. */
class Refused extends Error {}
