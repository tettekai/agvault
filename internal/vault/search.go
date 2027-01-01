package vault

import "strings"

// Query は、検索条件を表す。すべての条件を満たすファイルだけが見つかる。
type Query struct {
	Tags []string // すべて持つこと
	Text string   // 相対パスかタグ名に含まれること。空なら条件にしない
}

// tagSeparator は、SQL でタグ名をつなぐ区切り。タグ名に制御文字は使えないため衝突しない。
const tagSeparator = "\x1f"

// Search は、条件に合うファイルをパス順に返す。
//
// Text は単純な部分一致で探す。FTS5 の trigram は 3 文字未満の語に一致せず、
// 「画像」のような 2 文字の日本語を探せないため使わない。
func (v *Vault) Search(q Query) ([]File, error) {
	tags, err := normalizeTags(q.Tags)
	if err != nil {
		return nil, err
	}
	query := `SELECT l.path, COALESCE((
			SELECT group_concat(name, char(31)) FROM (
				SELECT t.name FROM file_tags ft JOIN tags t ON t.id = ft.tag_id
				WHERE ft.file_id = l.file_id ORDER BY t.name)
		), '') FROM locations l WHERE 1 = 1`
	var args []any
	for _, tag := range tags {
		query += ` AND l.file_id IN (SELECT ft.file_id FROM file_tags ft
			JOIN tags t ON t.id = ft.tag_id WHERE t.name = ?)`
		args = append(args, tag)
	}
	if text := normalize(q.Text); text != "" {
		query += ` AND (instr(l.search_key, ?) > 0 OR l.file_id IN (SELECT ft.file_id FROM file_tags ft
			JOIN tags t ON t.id = ft.tag_id WHERE instr(t.name, ?) > 0))`
		args = append(args, text, text)
	}
	rows, err := v.db.Query(query+" ORDER BY l.path", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []File
	for rows.Next() {
		var rel, joined string
		if err := rows.Scan(&rel, &joined); err != nil {
			return nil, err
		}
		tags := []string{}
		if joined != "" {
			tags = strings.Split(joined, tagSeparator)
		}
		files = append(files, v.file(rel, tags))
	}
	return files, rows.Err()
}

// TagCount は、タグ名と、そのタグが付いた今あるファイルの数を表す。
type TagCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

// Tags は、一度でも付けたことのあるタグを、DeleteTags で削除したものを除いて名前順に返す。
// 外したタグや、見つからなくなったファイルにだけ付いているタグは 0 件になる。
// usedOnly のときは、0 件のタグを除く。
func (v *Vault) Tags(usedOnly bool) ([]TagCount, error) {
	rows, err := v.db.Query(`SELECT t.name, count(l.path) AS files FROM tags t
		LEFT JOIN file_tags ft ON ft.tag_id = t.id
		LEFT JOIN locations l ON l.file_id = ft.file_id
		GROUP BY t.id HAVING files > 0 OR NOT ? ORDER BY t.name`, usedOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var counts []TagCount
	for rows.Next() {
		var c TagCount
		if err := rows.Scan(&c.Tag, &c.Count); err != nil {
			return nil, err
		}
		counts = append(counts, c)
	}
	return counts, rows.Err()
}
