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

// ErrTagInUse は、削除しようとしたタグがファイルに付いていることを表す。
var ErrTagInUse = errors.New("tag is in use")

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

// Tag は、すべてのファイルにタグを付け、付けたあとの状態を指定された順に返す。
// 未登録・変更済みのファイルは、その場で登録し直す。
// Vault になかったタグは新しく作り、Changes.CreatedTags に入れる。0 件で残っていたタグは含めない。
func (v *Vault) Tag(paths, names []string) ([]File, *Changes, error) {
	created := []string{}
	files, changes, err := v.updateTags(paths, names, func(tx *sql.Tx, fileID int64, tag string) error {
		inserted, err := tx.Exec("INSERT INTO tags (name) VALUES (?) ON CONFLICT DO NOTHING", tag)
		if err != nil {
			return err
		}
		n, err := inserted.RowsAffected()
		if err != nil {
			return err
		}
		if n > 0 {
			created = append(created, tag)
		}
		_, err = tx.Exec(`INSERT OR IGNORE INTO file_tags (file_id, tag_id)
			SELECT ?, id FROM tags WHERE name = ?`, fileID, tag)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	changes.CreatedTags = created
	return files, changes, nil
}

// Untag は、すべてのファイルからタグを外し、外したあとの状態を指定された順に返す。
// 付いていないタグを指定してもエラーにしない。同じ中身のコピーからも外れる。
func (v *Vault) Untag(paths, names []string) ([]File, *Changes, error) {
	return v.updateTags(paths, names, func(tx *sql.Tx, fileID int64, tag string) error {
		_, err := tx.Exec(`DELETE FROM file_tags
			WHERE file_id = ? AND tag_id = (SELECT id FROM tags WHERE name = ?)`, fileID, tag)
		return err
	})
}

// DeletedTag は、DeleteTags で指定されたタグごとの結果を表す。
type DeletedTag struct {
	Tag     string `json:"tag"`
	Deleted bool   `json:"deleted"` // 存在しないタグなら false
	Count   int    `json:"count"`   // 削除したときに、そのタグが付いていたファイルの数
}

// DeleteTags は、タグそのものを Vault から削除し、結果を指定された順に返す。
// 存在しないタグを指定してもエラーにしない（Untag と同じく、やり直しても結果が変わらない）。
//
// force でないときは、1 つでもファイルに付いているタグがあれば、何も変更せず ErrTagInUse を返す。
// 件数は Tags と同じ数え方なので、見つからなくなったファイルにだけ付いたタグは削除できる。
func (v *Vault) DeleteTags(names []string, force bool) ([]DeletedTag, error) {
	tags, err := normalizeTags(names)
	if err != nil {
		return nil, err
	}
	tx, err := v.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var results []DeletedTag
	var inUse []string
	seen := map[string]bool{}
	for _, tag := range tags {
		if seen[tag] {
			continue
		}
		seen[tag] = true
		result := DeletedTag{Tag: tag}
		if err := tx.QueryRow(`SELECT count(l.path) FROM tags t
			JOIN file_tags ft ON ft.tag_id = t.id
			JOIN locations l ON l.file_id = ft.file_id
			WHERE t.name = ?`, tag).Scan(&result.Count); err != nil {
			return nil, err
		}
		if result.Count > 0 {
			inUse = append(inUse, fmt.Sprintf("%q (files: %d)", tag, result.Count))
		}
		// file_tags の行は、外部キーの ON DELETE CASCADE で一緒に消える
		deleted, err := tx.Exec("DELETE FROM tags WHERE name = ?", tag)
		if err != nil {
			return nil, err
		}
		n, err := deleted.RowsAffected()
		if err != nil {
			return nil, err
		}
		result.Deleted = n > 0
		results = append(results, result)
	}
	if len(inUse) > 0 && !force {
		return nil, fmt.Errorf("%w: %s", ErrTagInUse, strings.Join(inUse, ", "))
	}
	return results, tx.Commit()
}

// updateTags は、ファイルを最新の中身で登録してから、タグごとに update を実行する。
// 1 つでも扱えないファイルがあれば、何も変更せずエラーを返す。
func (v *Vault) updateTags(paths, names []string, update func(tx *sql.Tx, fileID int64, tag string) error) ([]File, *Changes, error) {
	tags, err := normalizeTags(names)
	if err != nil {
		return nil, nil, err
	}
	var targets []observedFile
	seen := map[string]bool{}
	for _, path := range paths {
		rel, err := v.resolve(path)
		if err != nil {
			return nil, nil, err
		}
		if seen[rel] {
			continue
		}
		seen[rel] = true
		target, err := v.observeTarget(rel)
		if err != nil {
			return nil, nil, err
		}
		targets = append(targets, *target)
	}

	tx, err := v.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	changes := newChanges()
	if err := v.apply(tx, targets, nil, changes); err != nil {
		return nil, nil, err
	}
	ids := make([]int64, len(targets))
	for i, target := range targets {
		if err := tx.QueryRow("SELECT file_id FROM locations WHERE path = ?", target.path).Scan(&ids[i]); err != nil {
			return nil, nil, err
		}
		for _, tag := range tags {
			if err := update(tx, ids[i], tag); err != nil {
				return nil, nil, err
			}
		}
	}
	files := make([]File, len(targets))
	for i, target := range targets {
		current, err := tagsOf(tx, ids[i])
		if err != nil {
			return nil, nil, err
		}
		files[i] = v.file(target.path, current)
	}
	return files, changes, tx.Commit()
}

// observeTarget は、タグを変えるファイルを読む。通常のファイル以外はエラーにする。
func (v *Vault) observeTarget(rel string) (*observedFile, error) {
	info, err := os.Stat(v.abs(rel))
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", v.abs(rel))
	}
	return v.observe(rel, nil)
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
