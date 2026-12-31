// Package vault は、Vault（Vault ルートと SQLite DB）の操作を提供する。
package vault

import (
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/text/unicode/norm"
	_ "modernc.org/sqlite" // database/sql に "sqlite" ドライバを登録する
)

const (
	dirName       = ".agvault"
	dbName        = "vault.db"
	schemaVersion = 1
)

//go:embed schema.sql
var schemaSQL string

// ErrNotFound は、Vault が見つからないことを表す。
var ErrNotFound = errors.New("no vault found; run 'agvault init' in the directory you want to manage")

// Vault は、開いた Vault を表す。
type Vault struct {
	root string // シンボリックリンクを解決した絶対パス
	db   *sql.DB
}

// Root は、Vault ルートの絶対パスを返す。
func (v *Vault) Root() string { return v.root }

// Close は、DB を閉じる。
func (v *Vault) Close() error { return v.db.Close() }

// abs は、DB に保存した相対パスを絶対パスに直す。
func (v *Vault) abs(rel string) string {
	return filepath.Join(v.root, filepath.FromSlash(rel))
}

// Init は dir を Vault ルートにする。作成済みなら何もせず created=false を返す。
func Init(dir string) (root string, created bool, err error) {
	root, err = canonicalDir(dir)
	if err != nil {
		return "", false, err
	}
	if err := os.MkdirAll(filepath.Join(root, dirName), 0o755); err != nil {
		return "", false, err
	}
	db, err := openDB(root, "rwc")
	if err != nil {
		return "", false, err
	}
	defer db.Close()

	tx, err := db.Begin()
	if err != nil {
		return "", false, fmt.Errorf("open vault database: %w", err)
	}
	defer tx.Rollback()
	version, err := userVersion(tx)
	if err != nil {
		return "", false, err
	}
	if version != 0 {
		return root, false, checkVersion(version)
	}
	if _, err := tx.Exec(schemaSQL); err != nil {
		return "", false, fmt.Errorf("create schema: %w", err)
	}
	return root, true, tx.Commit()
}

// Find は、start から親ディレクトリへ順に Vault を探して開く。
func Find(start string) (*Vault, error) {
	dir, err := canonicalDir(start)
	if err != nil {
		return nil, err
	}
	for {
		ok, err := isRoot(dir)
		if err != nil {
			return nil, err
		}
		if ok {
			return open(dir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, ErrNotFound
		}
		dir = parent
	}
}

// Open は、root を Vault ルートとする Vault を開く。親ディレクトリは探さない。
func Open(root string) (*Vault, error) {
	dir, err := canonicalDir(root)
	if err != nil {
		return nil, err
	}
	ok, err := isRoot(dir)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("%s is not a vault root: %w", dir, ErrNotFound)
	}
	return open(dir)
}

func open(root string) (*Vault, error) {
	db, err := openDB(root, "rw")
	if err != nil {
		return nil, err
	}
	version, err := userVersion(db)
	if err == nil {
		err = checkVersion(version)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Vault{root: root, db: db}, nil
}

// openDB は、mode（rw / rwc）で DB を開く。パスに ? や # があっても壊れないよう URI として組み立てる。
//
// WAL は、ネットワークファイルシステムで動かないため使わない。
func openDB(root, mode string) (*sql.DB, error) {
	p := filepath.ToSlash(filepath.Join(root, dirName, dbName))
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // Windows の C:/... を file:///C:/... にする
	}
	dsn := "file://" + (&url.URL{Path: p}).EscapedPath() +
		"?mode=" + mode + "&_txlock=immediate&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open vault database: %w", err)
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

type queryer interface {
	QueryRow(query string, args ...any) *sql.Row
}

func userVersion(q queryer) (int, error) {
	var version int
	if err := q.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return 0, fmt.Errorf("read vault database: %w", err)
	}
	return version, nil
}

func checkVersion(version int) error {
	switch {
	case version == 0:
		return errors.New("vault is not fully initialized; run 'agvault init' again")
	case version != schemaVersion:
		return fmt.Errorf("vault schema version %d is not supported by this agvault (supports %d)", version, schemaVersion)
	}
	return nil
}

// isRoot は、dir に Vault の DB があるかを返す。
func isRoot(dir string) (bool, error) {
	info, err := os.Stat(filepath.Join(dir, dirName, dbName))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.Mode().IsRegular(), nil
}

// canonicalDir は、dir をシンボリックリンクを解決した絶対パスにする。
func canonicalDir(dir string) (string, error) {
	p, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if p, err = filepath.EvalSymlinks(p); err != nil {
		return "", err
	}
	info, err := os.Stat(p)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", p)
	}
	return p, nil
}

// resolve は、入力されたパスを Vault ルートからの相対パスにする。
//
// refresh が対象外にするもの（Vault ルートの外、隠しディレクトリ、別の Vault、
// シンボリックリンク）はエラーにし、tag と refresh で登録の範囲をそろえる。
func (v *Vault) resolve(path string) (string, error) {
	p, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	// 途中のディレクトリのリンクは解決し、末尾がリンクのものは断る。
	// Vault ルート自体をリンク経由で指定した場合は、同じ場所なので受け入れる。
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	if info.Mode()&fs.ModeSymlink != 0 && real != v.root {
		return "", fmt.Errorf("%s is a symbolic link, which is not supported", p)
	}
	rel, err := filepath.Rel(v.root, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s is outside the vault %s", real, v.root)
	}
	if rel == "." {
		return rel, nil
	}

	info, err = os.Stat(real)
	if err != nil {
		return "", err
	}
	dir := rel
	if !info.IsDir() {
		dir = filepath.Dir(rel)
	}
	for ; dir != "."; dir = filepath.Dir(dir) {
		skip, err := v.skipDir(filepath.Join(v.root, dir))
		if err != nil {
			return "", err
		}
		if skip {
			return "", fmt.Errorf("%s is in a hidden directory or another vault, which is not managed", real)
		}
	}
	return filepath.ToSlash(rel), nil
}

// skipDir は、Vault ルートの配下のディレクトリを対象外にするかを返す。
func (v *Vault) skipDir(dir string) (bool, error) {
	if strings.HasPrefix(filepath.Base(dir), ".") {
		return true, nil
	}
	return isRoot(dir)
}

// normalize は、検索とタグ名の比較に使う形（NFC・小文字）へそろえる。
func normalize(s string) string {
	return norm.NFC.String(strings.ToLower(norm.NFC.String(s)))
}
