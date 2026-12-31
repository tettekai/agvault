package vault

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"
)

// ErrInvalidTag は、使えないタグ名を表す。
var ErrInvalidTag = errors.New("invalid tag name")

// normalizeTags は、タグ名を検証して保存する形へそろえる。
func normalizeTags(names []string) ([]string, error) {
	tags := make([]string, 0, len(names))
	for _, name := range names {
		tag := normalize(strings.TrimSpace(name))
		if tag == "" {
			return nil, fmt.Errorf("%w: tag must not be empty", ErrInvalidTag)
		}
		if strings.ContainsFunc(tag, unicode.IsControl) {
			return nil, fmt.Errorf("%w: %q contains a control character", ErrInvalidTag, name)
		}
		tags = append(tags, tag)
	}
	return tags, nil
}

// Tag は、ファイルにタグを付け、付けたあとの状態を返す。
// 未登録・変更済みのファイルは、その場で登録し直す。
func (v *Vault) Tag(path string, names []string) (*File, *Changes, error) {
	return v.updateTags(path, names, func(tx *sql.Tx, fileID int64, tag string) error {
		if _, err := tx.Exec("INSERT INTO tags (name) VALUES (?) ON CONFLICT DO NOTHING", tag); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT OR IGNORE INTO file_tags (file_id, tag_id)
			SELECT ?, id FROM tags WHERE name = ?`, fileID, tag)
		return err
	})
}

// Untag は、ファイルからタグを外し、外したあとの状態を返す。
// 付いていないタグを指定してもエラーにしない。同じ中身のコピーからも外れる。
func (v *Vault) Untag(path string, names []string) (*File, *Changes, error) {
	return v.updateTags(path, names, func(tx *sql.Tx, fileID int64, tag string) error {
		_, err := tx.Exec(`DELETE FROM file_tags
			WHERE file_id = ? AND tag_id = (SELECT id FROM tags WHERE name = ?)`, fileID, tag)
		return err
	})
}

// updateTags は、ファイルを最新の中身で登録してから、タグごとに update を実行する。
func (v *Vault) updateTags(path string, names []string, update func(tx *sql.Tx, fileID int64, tag string) error) (*File, *Changes, error) {
	tags, err := normalizeTags(names)
	if err != nil {
		return nil, nil, err
	}
	rel, err := v.resolve(path)
	if err != nil {
		return nil, nil, err
	}
	info, err := os.Stat(v.abs(rel))
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%s is not a regular file", v.abs(rel))
	}
	observed, err := v.observe(rel, nil)
	if err != nil {
		return nil, nil, err
	}

	tx, err := v.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	changes := newChanges()
	if err := v.apply(tx, []observedFile{*observed}, nil, changes); err != nil {
		return nil, nil, err
	}
	var id int64
	if err := tx.QueryRow("SELECT file_id FROM locations WHERE path = ?", rel).Scan(&id); err != nil {
		return nil, nil, err
	}
	for _, tag := range tags {
		if err := update(tx, id, tag); err != nil {
			return nil, nil, err
		}
	}
	current, err := tagsOf(tx, id)
	if err != nil {
		return nil, nil, err
	}
	file := v.file(rel, current)
	return &file, changes, tx.Commit()
}

// tagsOf は、中身に付いたタグを名前順に返す。
func tagsOf(tx *sql.Tx, fileID int64) ([]string, error) {
	rows, err := tx.Query(`SELECT t.name FROM file_tags ft JOIN tags t ON t.id = ft.tag_id
		WHERE ft.file_id = ? ORDER BY t.name`, fileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tags := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		tags = append(tags, name)
	}
	return tags, rows.Err()
}
