package store

import "context"

// maxOwed keeps one hard item from crowding out the others.
const maxOwed = 4

// Owed tells how much more often each item of the notation lessons should come
// up. Items that are not in it are known, or new.
func (s *Store) Owed(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT item, owed FROM notation`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var item string
		var owed int
		if err := rows.Scan(&item, &owed); err != nil {
			return nil, err
		}
		out[item] = owed
	}
	return out, rows.Err()
}

// SaveNotation counts an answer: a miss makes its items come up more often, and
// every right answer takes one step of that back.
func (s *Store) SaveNotation(ctx context.Context, items []string, right bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, item := range items {
		if right {
			_, err = tx.ExecContext(ctx, `UPDATE notation SET owed = owed - 1 WHERE item = ?`, item)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO notation VALUES (?, 2) ON CONFLICT (item) DO UPDATE SET owed = min(owed + 2, ?)`, item, maxOwed)
		}
		if err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM notation WHERE owed <= 0`); err != nil {
		return err
	}
	return tx.Commit()
}

// Sample picks some of the player's games at random, with their moves.
func (s *Store) Sample(ctx context.Context, username string, n int) ([]Game, error) {
	from, args := Filter{Username: username}.from()
	rows, err := s.db.QueryContext(ctx, `SELECT `+gameColumns+`, g.pgn`+from+` ORDER BY random() LIMIT ?`, append(args, n)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Game
	for rows.Next() {
		var pgn string
		g, err := scanGame(rows.Scan, &pgn)
		if err != nil {
			return nil, err
		}
		g.PGN = pgn
		out = append(out, g)
	}
	return out, rows.Err()
}
