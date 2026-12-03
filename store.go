package main

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var priorities = []string{"", "high", "medium", "low"}

// parsePriority accepts a priority name in any case or its number, e.g. "High" or "1".
func parsePriority(s string) (int, error) {
	for i, p := range priorities[1:] {
		if strings.EqualFold(s, p) || s == strconv.Itoa(i+1) {
			return i + 1, nil
		}
	}
	return 0, fmt.Errorf("invalid priority %q (want high/1, medium/2 or low/3)", s)
}

// Todo states; DONE means done, any other state is open.
const (
	StateTodo    = "TODO"
	StateWait    = "WAIT"
	StateBlocked = "BLOCKED"
	StateDone    = "DONE"
)

type Todo struct {
	ID          int64
	Title       string
	Description string
	Category    string
	Priority    int
	State       string
	Created     int64 // unix seconds; 0 if unknown
	Completed   int64 // unix seconds; 0 if open or unknown
}

type Category struct {
	Name       string
	Persistent bool
	Active     int
}

type Store struct{ db *sql.DB }

// defaultCategory always exists and is persistent.
const defaultCategory = "default"

// schema is the version 0 base; change it only through migrations.
// No foreign key from todos to categories: done todos keep their category name
// after a non-persistent category is cleaned up.
const schema = `
CREATE TABLE IF NOT EXISTS categories (
	name       TEXT PRIMARY KEY,
	persistent INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS todos (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	title    TEXT NOT NULL,
	category TEXT NOT NULL,
	priority INTEGER NOT NULL CHECK (priority BETWEEN 1 AND 3),
	done     INTEGER NOT NULL DEFAULT 0
);
INSERT INTO categories (name, persistent) VALUES ('` + defaultCategory + `', 1)
	ON CONFLICT (name) DO UPDATE SET persistent = 1;`

// migrations[i] upgrades a database from user_version i to i+1; only ever append.
var migrations = []string{
	// Flip priorities from low=1..high=3 to high=1..low=3.
	`UPDATE todos SET priority = 4 - priority`,
	// created is NULL for todos added before this migration.
	`ALTER TABLE todos ADD COLUMN description TEXT NOT NULL DEFAULT '';
	ALTER TABLE todos ADD COLUMN created INTEGER;`,
	// completed is NULL for todos marked done before this migration.
	`ALTER TABLE todos ADD COLUMN completed INTEGER;`,
	// Queries keep filtering on done; SetState keeps it equal to state = 'DONE'.
	`ALTER TABLE todos ADD COLUMN state TEXT NOT NULL DEFAULT 'TODO' CHECK (state IN ('TODO', 'WAIT', 'BLOCKED', 'DONE'));
	UPDATE todos SET state = 'DONE' WHERE done = 1;`,
}

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	s := &Store{db}
	if err := s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(schema); err != nil {
			return err
		}
		var version int
		if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
			return err
		}
		if version > len(migrations) {
			return fmt.Errorf("database version %d is newer than this program supports (%d)", version, len(migrations))
		}
		for _, m := range migrations[version:] {
			if _, err := tx.Exec(m); err != nil {
				return err
			}
		}
		_, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, len(migrations)))
		return err
	}); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

// tx runs fn in a transaction and then drops every non-persistent category
// that no longer has active todos.
func (s *Store) tx(fn func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM categories WHERE persistent = 0
		AND name NOT IN (SELECT category FROM todos WHERE done = 0)`); err != nil {
		return err
	}
	return tx.Commit()
}

func ensureCategory(tx *sql.Tx, name string) error {
	_, err := tx.Exec(`INSERT OR IGNORE INTO categories (name, persistent) VALUES (?, 0)`, name)
	return err
}

func mustAffect(res sql.Result, err error, id int64) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("no active todo with id %d", id)
	}
	return nil
}

// Add inserts a todo from its Title, Description, Category and Priority.
func (s *Store) Add(t Todo) (id int64, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		if err := ensureCategory(tx, t.Category); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO todos (title, description, category, priority, created) VALUES (?, ?, ?, ?, ?)`,
			t.Title, t.Description, t.Category, t.Priority, time.Now().Unix())
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// Edit sets the Title, Description, Category and Priority of the open todo t.ID.
func (s *Store) Edit(t Todo) error {
	return s.tx(func(tx *sql.Tx) error {
		if err := ensureCategory(tx, t.Category); err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE todos SET title = ?, description = ?, category = ?, priority = ? WHERE id = ? AND done = 0`,
			t.Title, t.Description, t.Category, t.Priority, t.ID)
		return mustAffect(res, err, t.ID)
	})
}

// SetPriority sets the priority (1=high … 3=low) of the open todo id.
func (s *Store) SetPriority(id int64, priority int) error {
	if priority < 1 || priority >= len(priorities) {
		return fmt.Errorf("invalid priority %d (want 1, 2 or 3)", priority)
	}
	return s.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE todos SET priority = ? WHERE id = ? AND done = 0`, priority, id)
		return mustAffect(res, err, id)
	})
}

// SetState moves a todo to state. Entering DONE marks it done and records when;
// leaving DONE reopens it, recreating its category if it was cleaned up.
func (s *Store) SetState(id int64, state string) error {
	return s.tx(func(tx *sql.Tx) error {
		var cur, category string
		err := tx.QueryRow(`SELECT state, category FROM todos WHERE id = ?`, id).Scan(&cur, &category)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("no todo with id %d", id)
		}
		switch {
		case err != nil:
			return err
		case state == cur: // keep the original completed time
			return nil
		case state == StateDone:
			_, err = tx.Exec(`UPDATE todos SET state = ?, done = 1, completed = ? WHERE id = ?`, state, time.Now().Unix(), id)
			return err
		}
		if err := ensureCategory(tx, category); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE todos SET state = ?, done = 0, completed = NULL WHERE id = ?`, state, id)
		return err
	})
}

// Reopen moves a done todo back to TODO.
func (s *Store) Reopen(id int64) error {
	t, err := s.Get(id)
	if err == nil && t.State != StateDone {
		err = fmt.Errorf("no completed todo with id %d", id)
	}
	if err != nil {
		return err
	}
	return s.SetState(id, StateTodo)
}

func (s *Store) Remove(id int64) error {
	return s.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM todos WHERE id = ?`, id)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return fmt.Errorf("no todo with id %d", id)
			}
		}
		return err
	})
}

const todoColumns = `id, title, description, category, priority, state, COALESCE(created, 0), COALESCE(completed, 0)`

func scanTodo(row interface{ Scan(...any) error }) (t Todo, err error) {
	err = row.Scan(&t.ID, &t.Title, &t.Description, &t.Category, &t.Priority, &t.State, &t.Created, &t.Completed)
	return t, err
}

// Get returns one todo, done or not.
func (s *Store) Get(id int64) (Todo, error) {
	t, err := scanTodo(s.db.QueryRow(`SELECT `+todoColumns+` FROM todos WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return t, fmt.Errorf("no todo with id %d", id)
	}
	return t, err
}

// List returns the open todos ordered by priority (high first).
func (s *Store) List() ([]Todo, error) {
	return s.query(`done = 0 ORDER BY priority, id`)
}

// Completed returns the todos completed at or after since, newest first.
func (s *Store) Completed(since time.Time) ([]Todo, error) {
	return s.query(`done = 1 AND completed >= ? ORDER BY completed DESC, id DESC`, since.Unix())
}

func (s *Store) query(where string, args ...any) ([]Todo, error) {
	rows, err := s.db.Query(`SELECT `+todoColumns+` FROM todos WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var todos []Todo
	for rows.Next() {
		t, err := scanTodo(rows)
		if err != nil {
			return nil, err
		}
		todos = append(todos, t)
	}
	return todos, rows.Err()
}

// NewCategory creates a category or updates the persistent flag of an existing one.
func (s *Store) NewCategory(name string, persistent bool) error {
	if name == defaultCategory && !persistent {
		return fmt.Errorf("the %q category is always persistent", defaultCategory)
	}
	return s.tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO categories (name, persistent) VALUES (?, ?)
			ON CONFLICT (name) DO UPDATE SET persistent = excluded.persistent`, name, persistent)
		return err
	})
}

// RemoveCategory deletes a category, refusing while it still has active todos.
func (s *Store) RemoveCategory(name string) error {
	if name == defaultCategory {
		return fmt.Errorf("the %q category cannot be removed", defaultCategory)
	}
	return s.tx(func(tx *sql.Tx) error {
		var active int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM todos WHERE category = ? AND done = 0`, name).Scan(&active); err != nil {
			return err
		}
		if active > 0 {
			return fmt.Errorf("category %q still has %d active todo(s)", name, active)
		}
		res, err := tx.Exec(`DELETE FROM categories WHERE name = ?`, name)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return fmt.Errorf("no category %q", name)
			}
		}
		return err
	})
}

func (s *Store) Categories() ([]Category, error) {
	rows, err := s.db.Query(`SELECT c.name, c.persistent, COUNT(t.id) FROM categories c
		LEFT JOIN todos t ON t.category = c.name AND t.done = 0
		GROUP BY c.name ORDER BY c.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cats []Category
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.Name, &c.Persistent, &c.Active); err != nil {
			return nil, err
		}
		cats = append(cats, c)
	}
	return cats, rows.Err()
}
