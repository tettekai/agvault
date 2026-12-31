package vault

// SearchByTags は、指定したタグをすべて持つファイルの絶対パスを、パス順に返す。
func (v *Vault) SearchByTags(names []string) ([]string, error) {
	tags, err := normalizeTags(names)
	if err != nil {
		return nil, err
	}
	query, args := "SELECT l.path FROM locations l WHERE 1 = 1", []any{}
	for _, tag := range tags {
		query += ` AND l.file_id IN (SELECT ft.file_id FROM file_tags ft
			JOIN tags t ON t.id = ft.tag_id WHERE t.name = ?)`
		args = append(args, tag)
	}
	rows, err := v.db.Query(query+" ORDER BY l.path", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		paths = append(paths, v.abs(p))
	}
	return paths, rows.Err()
}
