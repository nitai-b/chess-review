# Chess review: free, open source game review for chess.com games

A self-hosted alternative to chess.com's Game Review. It imports your chess.com games, analyses them with
Stockfish on your own computer, and explains your mistakes in plain words. There is no review limit, no
subscription and no account to make.

![A blunder explained on the board, with the better move and what happens next](docs/game.png)

- **Game review**: accuracy, brilliant moves to blunders, the better move and why.
- **Practice your own mistakes**: puzzles made from your games, which come back until you know them.
- **Habits**: where you lose points, by part of the game, time left, opening and piece.
- **Progress**: your rating, accuracy and blunders, month by month.
- **Play Stockfish** at six levels, with a warning before you blunder.
- **Learn chess notation** at your own pace, with no clock.
- **AI chess coach** (optional): ask Claude or ChatGPT about a game, on your own plan.
- **Private**: games, reviews and chats are kept on your computer, and can be saved to a zip file.

| Practice | Habits | Notation |
| --- | --- | --- |
| ![A puzzle made from a mistake](docs/practice.png) | ![Mistakes by part of the game and time left](docs/habits.png) | ![A notation lesson](docs/notation.png) |

It opens in your browser, also on your phone. Go backend, Astro front end, one binary.
Games come from chess.com's [public API](https://www.chess.com/news/view/published-data-api), which needs only
your username. Lichess games cannot be imported yet.

## Install

### Download

Get the file for your computer from the [latest release](https://github.com/nitai-b/chess-review/releases/latest)
and unpack it. Stockfish is included.

| Computer | File ending in | Start it |
| --- | --- | --- |
| Windows | `windows-x86-64.zip` | double-click `chess-review.exe` |
| Mac with Apple silicon | `macos-apple-silicon.tar.gz` | `./chess-review` in a terminal |
| Mac with Intel | `macos-intel.tar.gz` | `./chess-review` in a terminal |
| Linux | `linux-x86-64.tar.gz` or `linux-arm64.tar.gz` | `./chess-review` in a terminal |

Then open http://127.0.0.1:7071. Windows and macOS open it by themselves, but warn first because the app is not
signed. On Windows, choose "More info" and "Run anyway". On a Mac, run `xattr -dr com.apple.quarantine .` in
the folder first. `SHA256SUMS` has the hashes of the files.

### Docker

```bash
docker run -d --name chess-review --restart unless-stopped \
  -p 127.0.0.1:7071:7071 -v chess-review:/data -e TZ=America/New_York \
  ghcr.io/nitai-b/chess-review
```

Or use [compose.yaml](compose.yaml) with `docker compose up -d`. Set `TZ` to your own time zone, so that a day of
practice ends at midnight. The AI chat does not work in Docker, since it needs Claude Code or Codex on the
same system. Everything else does.

### Build it yourself

This needs Go, Node and make, on Linux or macOS.

```bash
make engine     # downloads Stockfish 19 (hash checked)
make build
./chess-review
```

On Linux, `make install` sets it up as a systemd user service instead. For front-end work, keep the server
running and use `make dev`.

### Good to know

- **The app has no login**, so it only listens on your own computer. To reach it from your other devices, share
  it with your [Tailscale](https://tailscale.com) network: `tailscale serve --bg --https=8443 7071`. With Docker, do not leave
  out the `127.0.0.1:` unless everyone on your network may use it.
- Options: `-addr`, `-data`, `-engine`, `-open`, and `-workers` (engines to run in parallel, by default one less
  than the CPU count). `chess-review -h` lists them all.
- The AI chat has only been tried on Linux.
- Only on Linux can the app tell whether the computer is busy. Elsewhere background reviews keep to their limit
  per hour and number of cores, but do not wait for a quiet moment.

## Using it

- Enter your username once. The app then checks chess.com every 15 minutes and reviews new games
  by itself. Older games follow, newest first, while the computer is mostly idle.
- You choose how far back to go: the last 3 months, 6 months, year or everything. That limits which games are
  downloaded and which are reviewed by themselves. With fewer than 50 games in that time it goes back further,
  by whole months. Change it under "How far back?" on the Games page, or load older games at the end of the
  list. A shorter period deletes nothing.
- "Background reviews" at the bottom of the Games page limits how many older games are reviewed
  per hour (10 to start with) and how many processor cores that uses (one), or turns it off.
- **Home** has your latest game, five practice puzzles a day, and whether you leave fewer pieces
  hanging than you used to.
- On a phone, open the Tailscale address and use "Add to Home Screen" to get it as an app.
- **Play** is a full game against Stockfish, with a warning when you are about to blunder; see below.
- In a game, "Next highlight" plays the moves and stops at the moments that mattered, good and bad. At your own
  mistakes you can look for a better move, with a hint if you want one. That does not count as practice. "Show me" plays a line on the
  board. "Show engine details" adds the scores and engine lines.
- **Ask about this game** is a chat with the coach, one per game. It needs
  [Claude Code](https://code.claude.com) or [Codex](https://developers.openai.com/codex)
  installed and signed in on the computer that runs the app; see below.
- Arrow keys step, `N` presses the big button, `F` flips the board. Drag a piece to try something
  else. Pawns promote to a queen there.
- Quick, Standard and Deep search 150 thousand, 500 thousand and 2 million nodes per position.
- Variants such as Chess960 are skipped.

- **Habits** adds up your games: which openings score worst, and how often you slip by part of
  the game, time left, position and piece. Openings use every game; the rest needs reviews.
- **Progress**, next to Habits, shows your rating after every game, and your accuracy and blunders by
  month. It only says you are getting better or worse when your last games (up to 50) differ from as many
  before them by more than chance would explain.
- **Practice** turns your own mistakes into positions to solve. Any move that keeps your winning
  chances counts, not just the engine's. Missed positions return after 10 minutes, solved ones
  after 1, 3, 7, 21 and then 60 days.
- **Notation**, next to the puzzles, teaches you to read and write moves in five lessons: squares, pieces,
  captures, special moves, and naming a move yourself. There is no clock and no score. A slider sets how full
  the board is, from almost empty to every piece. The boards come from your own games, with pieces taken off,
  and what you miss comes up more often.
- Tap a dotted move, such as Nbd2, anywhere in the app to see what it means.
- The theme follows your system. The button at the top right switches it, and is remembered.

## How moves are judged

Engine scores become a win chance using Lichess's curve. A move is judged by how much it gave up:

| Loss | Verdict |
|---|---|
| none, engine's first choice | Best |
| up to 2 points | Excellent |
| up to 5 | Good |
| up to 10 | Inaccuracy |
| up to 20 | Mistake |
| more | Blunder |

- **Brilliant**: offers at least two points of material, is best or nearly so, and was not needed
  to win an already won game.
- **Great**: the only good move, by at least 15 points, and not a simple capture.
- **Miss**: the opponent had just slipped, and this move handed the chance back.
- **Slips** on the Habits page are mistakes, misses and blunders, not inaccuracies.
- **Book**: the position is in the [lichess opening set](https://github.com/lichess-org/chess-openings) (CC0).

The explanations on the board are not written by the engine or an AI model (only the chat is). The app replays Stockfish's line and
looks for hanging pieces, removed defenders, forks, pins, skewers, discovered attacks and mates.
A tactic is only named if the line really wins something with it. They are worked out when a game
is opened, so older reviews improve along with the app.

Accuracy uses Lichess's published formula. chess.com's is private, so the numbers differ: in ten
test games they were usually within about 10 points, and up to 21 apart in games full of blunders.

## Playing the computer

There are six levels. Stockfish's own strength limit does not go down to beginners, so the app has it
rate every legal move and then picks one at random, good moves more often. The second level, Casual, is
tuned to slip as often as real players rated about 500 did in the same positions. The levels are not
ratings, and the ones above Casual are only known to be stronger, not by how much.

When your move gives up more than 20 points of win chance, the game stops and asks you to look again,
every time, three times a game or never. It says why only if you ask, and there is no other undo. A
missed chance is not pointed out, since that would tell you it is there; the review afterwards does.

Finished games are reviewed like the others. Blunders become practice puzzles, also those you took back.
These games are in the Games list, but not in Habits. There is no clock, a game carries on where you
left it on any device, and one game can be going at a time.

## Questions about a game

The chat can be answered by Claude or by ChatGPT. It runs the program you installed, as you, so
questions count towards your own plan or API key, and the app never sees or stores your sign-in:

| Answered by | Install | Sign in |
| --- | --- | --- |
| Claude | [Claude Code](https://code.claude.com) | run `claude` and follow the steps |
| ChatGPT | [Codex](https://developers.openai.com/codex), `npm install -g @openai/codex` | `codex login` |

With both installed, a menu under the question box switches between them, and the app remembers your
choice. A chat keeps its earlier messages when you switch, so they are then sent to the other one.

The coach gets the game, its review and your question. It has a tool that checks moves with Stockfish
through this app. It cannot run commands or change files, and your own MCP servers are turned off. Codex
still reads your global `~/.codex/AGENTS.md`, if you have one. Chats are kept in the app's database until
you delete them, one at a time in the game or all at once at the bottom of the Games page.

`-chat-model` picks the Claude model (`sonnet` by default) and `-codex-model` the Codex one (Codex's own
default if you leave it out). Codex support uses its app-server's experimental tool calls, tested with
Codex 0.180.0, so a later version may need a change here.

Anyone who can open the app can ask questions on your plan, so only share it with people you trust. If
you want to offer the app to others as a service, read
[Anthropic's terms](https://code.claude.com/docs/en/legal-and-compliance) and OpenAI's first. Anthropic's
say plan sign-ins are for a person's own use, and services need API keys.

## Backup and moving to another computer

"Your data" at the bottom of the Games page saves everything worth keeping to a zip file and reads it back:
games, reviews, practice progress, notation lessons, chats, games against the computer and settings. The
same from a terminal, also while the app is running (with `-data` first if you use another directory):

```bash
chess-review export              # chess-review-2026-12-30.zip, or give a name
chess-review check  backup.zip   # what is in it, and what would be new
chess-review import backup.zip
```

- **An import only adds.** Nothing is deleted. Where both sides have something, the newer review, the puzzle
  with more attempts and the longer chat are kept. An import is saved completely or not at all.
- **Every file is checked first**, whichever way it comes in. Damaged, incomplete and oversized files are refused, and so is anything the
  app could not have written itself: unknown files, fields or settings, links to other sites, illegal moves,
  or a review that does not fit its game. The file is never unpacked to disk.
- The check cannot tell who made a file. Someone could make a valid one with invented games or chats, so
  only import files you trust.
- The file is not encrypted, and your chats are in it.
- It has to belong to the player the app is set to, or go into an app that has none yet.

Inside are `manifest.json`, `progress.json` and `games.jsonl` with one game per line. Fetched months and
queued reviews are left out, since the app works those out again.

## Layout

- `internal/chesscom` API client, `internal/engine` UCI driver, `internal/review` verdicts,
  `internal/openings` book, `internal/patterns` habits across games,
  `internal/practice` repeat schedule, `internal/play` rules and levels against the computer, `internal/coach` runs Claude Code or Codex, `internal/store` SQLite
- `sync.go` imports, `jobs.go` reviews, `idle.go` CPU check; `server.go`, `home.go`,
  `practice.go`, `notation.go`, `play.go` and `chat.go` HTTP API; `export.go` zip files, in the app and the terminal
- `web/` Astro site, embedded into the binary

## License

Copyright (C) 2026 nitai-b. Free software under the GNU General Public License, version 3 or
any later version; see [LICENSE](LICENSE).

The board is [chessground](https://github.com/lichess-org/chessground) (GPL-3.0-or-later), which
is built into the app, and the knight is from its cburnett piece set by Colin M.L. Burnett. [Stockfish](https://github.com/official-stockfish/Stockfish) (GPL-3.0) is
not part of this repository. `make engine` downloads the official release, and the downloads and the Docker image
contain it unchanged, with its license and source. The app runs it as a separate program. The licenses of
everything built into the app are in `THIRD-PARTY-LICENSES.txt` there.

This project is not affiliated with chess.com or Lichess.
