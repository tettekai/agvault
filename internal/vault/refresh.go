package vault

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// File は、ファイルとそのタグを表す。
type File struct {
	Path    string   `json:"path"`     // 絶対パス
	RelPath string   `json:"rel_path"` // Vault ルートからの相対パス（区切りは/）
	Tags    []string `json:"tags"`
}

// file は、Vault ルートからの相対パスから File を作る。
func (v *Vault) file(rel string, tags []string) File {
	return File{Path: v.abs(rel), RelPath: rel, Tags: tags}
}

// Changes は、登録内容の変化を表す。
type Changes struct {
	Added     int `json:"added"`
	Changed   int `json:"changed"`
	Unchanged int `json:"unchanged"`
	Removed   int `json:"removed"`
	// Inherited は、編集されたとみなしてタグを引き継いだファイル。
	Inherited []File `json:"inherited"`
	// Missing は、タグ付きのまま Vault から見つからなくなったファイル。
	Missing []File `json:"missing"`
	// CreatedTags は、Tag で新しく作られたタグ（指定された順）。Tag 以外では nil のまま。
	// refresh の JSON には関係しないので出さない。
	CreatedTags []string `json:"-"`
}

func newChanges() *Changes {
	// JSON で null にならないよう、空のスライスにしておく
	return &Changes{Inherited: []File{}, Missing: []File{}}
}

// location は、locations の 1 行を表す。
type location struct {
	fileID  int64
	size    int64
	mtimeNS int64
}

// observedFile は、ディスク上で見つけたファイルを表す。
type observedFile struct {
	path    string // Vault ルートからの相対パス
	hash    string
	size    int64
	mtimeNS int64
}

// Refresh は、path の配下をディスクの状態に合わせる。
//
// 走査とハッシュ計算を先に済ませ、DB のロックは最後の書き込みの間だけ取る。
// 途中で読めないものがあれば、何も変更せずエラーを返す。
func (v *Vault) Refresh(path string) (*Changes, error) {
	scope, err := v.resolve(path)
	if err != nil {
		return nil, err
	}
	known, err := v.locationsUnder(scope)
	if err != nil {
		return nil, err
	}

	changes := newChanges()
	var updates []observedFile
	missing := known // 見つかったものを消していき、残りを「消えたファイル」とする
	walk := func(p string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && p != v.abs(scope) {
			return nil // 走査中に消えた
		}
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if p == v.abs(scope) {
				return nil
			}
			skip, err := v.skipDir(p)
			if err == nil && skip {
				return filepath.SkipDir
			}
			return err
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(v.root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		var prev *location
		if loc, ok := known[rel]; ok {
			prev = &loc
		}
		file, err := v.observe(rel, prev)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		delete(missing, rel)
		if file == nil {
			changes.Unchanged++
		} else {
			updates = append(updates, *file)
		}
		return nil
	}
	if err := filepath.WalkDir(v.abs(scope), walk); err != nil {
		return nil, err
	}

	removed := make([]string, 0, len(missing))
	for p := range missing {
		removed = append(removed, p)
	}
	sort.Strings(removed)
	if len(updates) == 0 && len(removed) == 0 {
		return changes, nil
	}

	tx, err := v.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := v.apply(tx, updates, removed, changes); err != nil {
		return nil, err
	}
	return changes, tx.Commit()
}

// locationsUnder は、scope の配下の登録を返す。
func (v *Vault) locationsUnder(scope string) (map[string]location, error) {
	query, args := "SELECT path, file_id, size, mtime_ns FROM locations", []any{}
	if scope != "." {
		prefix := scope + "/"
		query += " WHERE path = ? OR substr(path, 1, length(?)) = ?"
		args = append(args, scope, prefix, prefix)
	}
	rows, err := v.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := map[string]location{}
	for rows.Next() {
		var p string
		var loc location
		if err := rows.Scan(&p, &loc.fileID, &loc.size, &loc.mtimeNS); err != nil {
			return nil, err
		}
		found[p] = loc
	}
	return found, rows.Err()
}

// observe は、ファイルを読んでハッシュを計算する。
// prev とサイズ・更新日時が同じなら、変更なしとみなして nil を返す。
func (v *Vault) observe(rel string, prev *location) (*observedFile, error) {
	f, err := os.Open(v.abs(rel))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// 読む前の更新日時を記録する。読んでいる間に変わっても、次の refresh で読み直せる。
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", v.abs(rel))
	}
	mtime := info.ModTime().UnixNano()
	if prev != nil && prev.size == info.Size() && prev.mtimeNS == mtime {
		return nil, nil
	}
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", v.abs(rel), err)
	}
	return &observedFile{path: rel, hash: hex.EncodeToString(h.Sum(nil)), size: size, mtimeNS: mtime}, nil
}

// apply は、見つけた変更を DB に書き、changes に結果を足す。
//
// 同じパスの中身が変わったら編集とみなし、元のタグを新しい中身へ引き継ぐ。
// ただし、すでに登録済みの中身には引き継がない。名前を入れ替えただけの 2 つの
// ファイルで、互いのタグが混ざるのを防ぐため。
func (v *Vault) apply(tx *sql.Tx, updates []observedFile, removed []string, changes *Changes) error {
	created := map[int64]bool{} // この処理で初めて見た中身
	detached := map[int64]string{}

	for _, file := range updates {
		var oldID int64
		err := tx.QueryRow("SELECT file_id FROM locations WHERE path = ?", file.path).Scan(&oldID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		id, isNew, err := upsertFile(tx, file)
		if err != nil {
			return err
		}
		if isNew {
			created[id] = true
		}
		if _, err := tx.Exec(`INSERT INTO locations (path, file_id, size, mtime_ns, search_key) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (path) DO UPDATE SET file_id = excluded.file_id, size = excluded.size, mtime_ns = excluded.mtime_ns`,
			file.path, id, file.size, file.mtimeNS, normalize(file.path)); err != nil {
			return err
		}

		switch {
		case oldID == 0:
			changes.Added++
		case oldID == id:
			changes.Unchanged++ // 更新日時だけが変わった
		default:
			changes.Changed++
			if !created[id] {
				detached[oldID] = file.path
				continue
			}
			tags, err := tagsOf(tx, oldID)
			if err != nil {
				return err
			}
			if len(tags) == 0 {
				continue
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO file_tags (file_id, tag_id)
				SELECT ?, tag_id FROM file_tags WHERE file_id = ?`, id, oldID); err != nil {
				return err
			}
			changes.Inherited = append(changes.Inherited, v.file(file.path, tags))
		}
	}

	for _, p := range removed {
		var id int64
		err := tx.QueryRow("DELETE FROM locations WHERE path = ? RETURNING file_id", p).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			continue // 同時に動いた別の処理が先に消した
		}
		if err != nil {
			return err
		}
		changes.Removed++
		detached[id] = p
	}

	return v.reportMissing(tx, detached, changes)
}

// reportMissing は、パスから外れた中身のうち、タグ付きでどこにも残っていないものを記録する。
func (v *Vault) reportMissing(tx *sql.Tx, detached map[int64]string, changes *Changes) error {
	for id, p := range detached {
		var exists bool
		if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM locations WHERE file_id = ?)", id).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		tags, err := tagsOf(tx, id)
		if err != nil {
			return err
		}
		if len(tags) > 0 {
			changes.Missing = append(changes.Missing, v.file(p, tags))
		}
	}
	sort.Slice(changes.Missing, func(i, j int) bool {
		return strings.Compare(changes.Missing[i].Path, changes.Missing[j].Path) < 0
	})
	return nil
}

// upsertFile は、中身を登録して ID を返す。isNew は、初めて登録したかを表す。
func upsertFile(tx *sql.Tx, file observedFile) (id int64, isNew bool, err error) {
	err = tx.QueryRow("SELECT id FROM files WHERE hash = ?", file.hash).Scan(&id)
	if err == nil || !errors.Is(err, sql.ErrNoRows) {
		return id, false, err
	}
	err = tx.QueryRow("INSERT INTO files (hash, size, registered_at) VALUES (?, ?, ?) RETURNING id",
		file.hash, file.size, time.Now().Unix()).Scan(&id)
	return id, true, err
}
