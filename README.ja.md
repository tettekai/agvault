# agvault

[English](https://github.com/tettekai/agvault/blob/main/README.md)

軽量ファイルタグ付けシステムです。常駐せずに動作し、CLI から操作できるのが特徴です。主に、
AI エージェントで使うことを想定しています。

ファイルは中身のハッシュで識別されるため、移動や改名をしてもタグが残ります。

> **注意:** 開発の初期段階のため、コマンドや DB の形式は変わることがあります。

## インストール

macOS と Linux では、次のコマンドでカレントディレクトリにダウンロードできます。必要なのは
このファイル 1 つだけです。

```bash
os="$(uname -s | tr '[:upper:]' '[:lower:]')"
arch="$(uname -m | sed -e 's/x86_64/amd64/' -e 's/aarch64/arm64/')"
curl -fsSL -o agvault "https://github.com/tettekai/agvault/releases/latest/download/agvault_${os}_${arch}"
chmod +x agvault
./agvault --version
```

Windows では、[Releases](https://github.com/tettekai/agvault/releases/latest) から
`agvault_windows_amd64.exe` または `agvault_windows_arm64.exe` をダウンロードします。

macOS で、ブラウザからダウンロードしたファイルが警告で止められるときは、
`xattr -d com.apple.quarantine <ファイル>` を実行します。

## ソースからのビルド

`go.mod` に書かれたバージョン以上の Go が必要です。C コンパイラは要りません。

```bash
go build -o agvault .
```

## 使い方

```bash
# agvault に PATH を通してある場合の例
cd ~/my-files
agvault init                        # このディレクトリを Vault ルートにする
agvault refresh                     # 配下のファイルを登録・更新する
agvault tag images/cat.png images/dog.png -t favorite   # 複数のファイルにまとめて付ける
agvault tag images/cat.png -t 猫
agvault search -t favorite -t 猫    # 両方のタグを持つファイルの絶対パスを表示する
agvault search -q 画像              # 相対パスかタグ名に「画像」を含むファイルを探す
agvault untag images/cat.png -t 猫
agvault tags                        # タグと件数を一覧する（--used で 0 件のタグを除く）
agvault delete-tag -t 猫            # 使わなくなったタグを一覧からも削除する
```

`agvault init` を実行したディレクトリを、**Vault ルート** と呼びます。

- デフォルトでは、カレントディレクトリが所属する Vault に対して操作を行います（カレント
  ディレクトリから親ディレクトリを順に探します）。別の場所から操作するときは、
  `--vault <Vault ルート>` を付けます。
- DB は、Vault ルートの `.agvault/vault.db` に保存されます。Vault ルートのディレクトリごと移動・
  コピーしても、タグをそのまま使えます。
- 相対パスは、Vault ルートではなく、カレントディレクトリを基準に解釈されます。
- 隠しディレクトリ内のファイル、シンボリックリンク、配下にある別の Vault に属するファイルは
  対象外です。
- 検索できるのは、最後に `refresh` した時点のファイルです。`init` の直後と、ファイルの追加・
  編集・移動・削除をしたあとは、`refresh` を実行してください。
- `tag` で、Vault にまだないタグを付けると、`created: <タグ>` と表示されます。打ち間違いや
  表記ゆれに気づく手がかりになります。
- `untag` は指定したファイルからタグを外し、`delete-tag` はタグそのものを Vault から削除します。
  ファイルに付いているタグを `delete-tag` で削除するには、`--force` が必要です。削除したタグは
  元に戻せません。
- `-q` では、大文字と小文字が区別されません。ディレクトリ名も検索の対象です。
- `--json` を付けると、結果が 1 行 1 件の JSON で表示されます。項目は、各コマンドの `--help` に
  書かれています。
- 終了コードは、成功が 0、実行時エラーが 1、使い方の誤りが 2 です。検索結果が 0 件でも
  0 を返します。

## タグの引き継ぎ

- 同じ中身のファイルは、タグを共有します。移動や改名をしたファイルのタグは、次の `refresh` の
  あとも残ります。
- 同じパスのまま編集したファイルのタグは、次の `refresh` で新しい中身へ引き継がれ、
  `inherited:` と表示されます。無関係なファイルで上書きした場合も、編集と区別できないため
  引き継がれます。
- `refresh` の前に編集と改名の両方をしたファイルのタグは、引き継がれません。見つからなく
  なったタグ付きファイルは、`missing:` と表示されるので、
  必要に応じて新しいファイルにタグを付け直してください。
- 複数の端末から同時に書き込む同期ディレクトリ（iCloud など）では、DB が壊れるおそれがあります。

## ライセンス

[MIT](https://github.com/tettekai/agvault/blob/main/LICENSE)
