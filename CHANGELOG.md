# Changelog

このプロジェクトの主な変更点を記録します。
形式は [Keep a Changelog](https://keepachangelog.com/ja/1.1.0/) に、
バージョニングは [Semantic Versioning](https://semver.org/lang/ja/) に、
それぞれ準じています。

## [Unreleased]

### Added

- タグそのものを Vault から削除する `agvault delete-tag -t <タグ>` を足した。ファイルに付いているタグは、`--force` を付けたときだけ削除される
- `agvault tag` で新しく作られたタグを `created: <タグ>` の行で表示するようにした。`--json` では `created_tags` に入る

## [0.1.0] - 2026-12-31

### Added

- Vault を作る `agvault init`、ファイルを登録・更新する `agvault refresh`、タグを付ける `agvault tag`（複数のファイルを指定できる）、タグで探す `agvault search -t` を足した
- タグを外す `agvault untag`、タグ名と件数を一覧する `agvault tags`（`--used` で 0 件のタグを除く）、パスとタグ名の部分一致で探す `agvault search -q` を足した
- 結果を 1 行 1 件の JSON で表示する `--json` を足した
- macOS・Linux・Windows（それぞれ amd64 / arm64）向けのバイナリを GitHub Releases で配布するようにした
