import { $ } from './api';

const root = document.documentElement;
const button = $<HTMLButtonElement>('#theme');
const system = matchMedia('(prefers-color-scheme: dark)');

const systemTheme = () => (system.matches ? 'dark' : 'light');
const current = () => root.dataset.theme ?? systemTheme();

function label() {
  const other = current() === 'dark' ? 'light' : 'dark';
  button.dataset.to = other; // picks the icon
  button.title = `Switch to ${other} mode`;
  button.setAttribute('aria-label', button.title);
}

function apply(theme: string | undefined) {
  if (theme) root.dataset.theme = theme;
  else delete root.dataset.theme;
  label();
}

button.addEventListener('click', () => {
  const next = current() === 'dark' ? 'light' : 'dark';
  // Going back to what the system uses means following the system again.
  const chosen = next === systemTheme() ? undefined : next;
  apply(chosen);
  try {
    if (chosen) localStorage.setItem('theme', chosen);
    else localStorage.removeItem('theme');
  } catch {} // storage may be blocked; the toggle still works for this page
});

system.addEventListener('change', label);
// Keeps other open tabs in step.
addEventListener('storage', (e) => {
  if (e.key === 'theme' || e.key === null) apply(e.newValue ?? undefined);
});

label();
