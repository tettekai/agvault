# プロジェクト概要
軽量なファイルタグ付けシステム（`agvault`）。常駐せずに動作し、CLI から操作できる。主に AI
エージェントでの利用を想定するが、専用ではない。単一バイナリを取ってくるだけで使い始められる
ことを最優先にする。

- Go で書き、cgo は使わない（C コンパイラなしで全環境向けにビルドするため）
- 常駐プロセスを持たない。コマンドを実行したときだけ動く
- 将来 MCP などで包みやすいよう、出力と終了コードを単純に保つ

# 設計の決まり
- Vault ルートの `.agvault/vault.db` に SQLite の DB を置く。DB には Vault ルートからの相対パス
  （区切りは `/`）で保存し、出力は絶対パスにする。入力の相対パスはカレントディレクトリが基準
- 中身（`files`、SHA-256 で一意）と場所（`locations`）を分ける。タグは中身に付ける
- 同じパスの中身が変わったら、初めて見る中身のときだけ元のタグを引き継ぐ。登録済みの中身に
  引き継ぐと、名前を入れ替えた 2 つのファイルでタグが混ざる
- `refresh` は、読めないものがあれば何も変更せずエラーにする。ハッシュ計算中は DB をロックしない
- `tag` と `refresh` の対象範囲（隠しディレクトリ・シンボリックリンク・別の Vault を除く）をそろえる
- WAL は使わない（ネットワークファイルシステムで動かないため）
- タグ名と検索キーは NFC・小文字にそろえる（macOS の濁点が分かれたファイル名への対応）
- スキーマを変えるときは `user_version` を上げ、既存の DB を移行する
- 終了コード: 成功 0、実行時エラー 1、使い方の誤り 2。検索結果が 0 件でも 0

# 開発ルール
このリポジトリは後で OSS として公開する。コミット履歴も公開されるため、最初から公開される
前提で書き、秘匿情報・個人情報・他の非公開リポジトリの内容を入れない。

- セキュリティ懸念事項があれば遠慮なく伝える
- 公開する関数・型と、意図が読み取りにくい処理には、日本語でコメントを書く
- エラーメッセージとコマンドのヘルプ・出力は英語で書く
- 利用者向けドキュメントは **日本語が正**、英語はその翻訳（AI 翻訳でよい）。`README.ja.md`（正）を
  直し、同じ変更で `README.md`（英訳）にも反映する。英語ファイルの先頭には、日本語版が正である旨と
  翻訳である旨を書く
- 用語は「ディレクトリ」（英語は directory）と「Vault ルート」（vault root）に統一し、「フォルダ」（folder）や
  単なる「ルート」は使わない
- 依存は `go.mod` で管理する。cgo が必要なライブラリは足さない

## CHANGELOG
- 利用者に見える変更（コマンド / 出力 / DB の形式 / 互換性）は、同じ PR で `CHANGELOG.md` の
  `[Unreleased]` に日本語で追記する。無い場合はファイルの一番上に追加する
- テストやコメントのみの変更は書かない
- 案内しているコマンドの使い方・出力・DB の互換性を壊す変更には **BREAKING** と書く

## リリース
1. develop で `CHANGELOG.md` の `[Unreleased]` を `[X.Y.Z] - YYYY-MM-DD` に変え、その上に空の
   `[Unreleased]` を足す PR をマージする
2. develop から main への PR をマージする（macOS と Windows のテストもここで動く）
3. GitHub の Actions の画面で「Release」を main に対して実行する。CHANGELOG の最新バージョンで、
   バイナリ付きの draft Release ができる
4. 人が内容を確かめて公開する。`vX.Y.Z` のタグは公開したときに作られるので、先に付けない

# テスト
コードを変更したら、タスク終了前に必ず以下を実行し、失敗したら直してから完了とする。

- `gofmt -l .`（何も出ないこと）
- `go vet ./...`
- `go test ./...`

DB とファイル操作のテストは、モックを使わず `t.TempDir()` の本物のファイルで行う。

# ブランチ戦略
- main / develop への直接 push は禁止。必ず PR 経由でマージする
- 普段は main に触れない。develop の最新から作業ブランチを切り、develop 向け PR を作る
- 作業ブランチを自分で切るとき: `issue-{番号}-{概要}`。Issue が無ければ `{概要}` だけにする
- すでに作業ブランチが割り当てられているときは、そのまま進める
- `develop` / `main` / `feature/…` が作業ブランチに指定されているときは、base の指定として扱う
- 長期ブランチ（`feature/{番号}-{概要}`）を使うのは、指示があったときだけ

# Git commit messages
Use Conventional Commits, in English.

```
type: short summary
```

Allowed types: `feat`, `fix`, `refactor`, `test`, `docs`, `chore`.
Add a scope when it helps (`feat(cli): ...`).

- subject in imperative mood (`add`, `remove`, `fix`)
- no trailing period
- one logical change per commit
- do not rewrite published history

対応する Issue があれば、本文の末尾（`Co-Authored-By` などの前）に独立した行で書く。
`fix` は `Fixes #123`、それ以外は `Closes #123`。

# Pull request descriptions
Write the PR title and body in English. Keep it short.
見出しは `.github/pull_request_template.md` に合わせる。

- `Closes #N` / `Fixes #N` は `## Related issues` に書く。Issue が無ければ行を消す
- マージ後に人が確かめる項目は `### Post-merge manual checks` に `- [ ]` で書く。無ければ `None`
- テストや CI で確かめられる項目は `## Test plan` に書く
- 依頼者名や、Claude のプロジェクト・スレッド・セッションへのリンクは、PR の本文にもコミットメッセージにも
  入れない（公開後に見る人には開けないため）。`Generated with Claude Code` と `Co-Authored-By` は残してよい

# コード構成
| 場所 | 役割 |
|------|------|
| `main.go` | エントリポイント。`internal/cli` を呼ぶだけ |
| `internal/cli/` | コマンドの定義・出力・終了コード |
| `internal/vault/vault.go` | Vault の作成・探索・DB 接続・パスの解決 |
| `internal/vault/refresh.go` | 走査・ハッシュ計算・タグの引き継ぎ |
| `internal/vault/tag.go` / `search.go` | タグの付け外し / 検索とタグの一覧 |
| `internal/vault/schema.sql` | DB のスキーマ |
