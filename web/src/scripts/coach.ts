import { $, h, type Idea } from './api';
import { play, type createBoard } from './board';

// What the coach says on the pages where you move the pieces.

export const headline = (tone: string, ...text: (Node | string)[]) => h('div', { className: 'headline' }, h('span', { className: tone }, ...text));
export const button = (label: string, onclick: () => void, primary = false) => h('button', { onclick, className: primary ? 'primary' : '' }, label);
export const link = (label: string, onclick: () => void) => h('button', { onclick, className: 'link', type: 'button' }, label);
export const buttons = (...all: (Node | '')[]) => h('div', { className: 'buttons' }, ...all);

let closed = false; // the popup was closed, and nothing else has been said since

/** Says something. On phones a popup comes up from the bottom, so the board stays in view.
 *  Closing it puts the same words under the board. */
export function say(popup: boolean, ...all: (Node | string)[]) {
  const el = $('#knight');
  if (!popup) closed = false;
  const up = popup && !closed;
  if (up && !el.classList.contains('popup')) scrollTo(0, 0);
  el.classList.toggle('popup', up);
  const close = () => {
    closed = true;
    el.classList.remove('popup');
  };
  $('#coach').replaceChildren(...all, up ? h('button', { className: 'close', type: 'button', ariaLabel: 'Close', onclick: close }, '✕') : '');
}

/** Plays a line on the board. `show` gets how many of its moves to show. */
export const showMe = (ground: ReturnType<typeof createBoard>, idea: Idea, show: (count: number) => void) =>
  button('▶ Show me', () => play(ground, idea, show));
