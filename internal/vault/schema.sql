-- 中身（files）と場所（locations）を分ける。タグは中身に付く。
CREATE TABLE files (
  id            INTEGER PRIMARY KEY,
  hash          TEXT    NOT NULL UNIQUE, -- SHA-256（16進小文字）
  size          INTEGER NOT NULL,
  registered_at INTEGER NOT NULL         -- 初めて登録した日時（UNIX秒）
) STRICT;

CREATE TABLE locations (
  path       TEXT    PRIMARY KEY,        -- Vault ルートからの相対パス（区切りは/）
  file_id    INTEGER NOT NULL REFERENCES files(id),
  size       INTEGER NOT NULL,           -- size と mtime_ns が同じなら再計算を省く
  mtime_ns   INTEGER NOT NULL,
  search_key TEXT    NOT NULL            -- path を NFC 正規化・小文字化したもの
) STRICT;
CREATE INDEX idx_locations_file ON locations(file_id);

CREATE TABLE tags (
  id   INTEGER PRIMARY KEY,
  name TEXT NOT NULL UNIQUE              -- NFC 正規化・小文字化して保存
) STRICT;

CREATE TABLE file_tags (
  file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
  tag_id  INTEGER NOT NULL REFERENCES tags(id)  ON DELETE CASCADE,
  PRIMARY KEY (file_id, tag_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX idx_file_tags_tag ON file_tags(tag_id, file_id);

PRAGMA user_version = 1;
