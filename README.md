# agvault

> This README is a translation of the Japanese original,
> [README.ja.md](https://github.com/tettekai/agvault/blob/main/README.ja.md). If the two
> differ, the Japanese version is authoritative.

A lightweight file tagging system. It runs without a background process and is operated
from the command line. It is mainly intended for use by AI agents.

Files are identified by a hash of their content, so tags survive moves and renames.

> **Note:** This project is at an early stage, and commands and the database format may
> change.

## Install

On macOS and Linux, these commands download agvault to the current directory. This single file
is all you need.

```bash
os="$(uname -s | tr '[:upper:]' '[:lower:]')"
arch="$(uname -m | sed -e 's/x86_64/amd64/' -e 's/aarch64/arm64/')"
curl -fsSL -o agvault "https://github.com/tettekai/agvault/releases/latest/download/agvault_${os}_${arch}"
chmod +x agvault
./agvault --version
```

On Windows, download `agvault_windows_amd64.exe` or `agvault_windows_arm64.exe` from
[Releases](https://github.com/tettekai/agvault/releases/latest).

If macOS blocks a file you downloaded with a browser, run
`xattr -d com.apple.quarantine <file>`.

## Build from source

You need Go at the version in `go.mod` or later. No C compiler is required.

```bash
go build -o agvault .
```

## Usage

```bash
# This example assumes agvault is on your PATH
cd ~/my-files
agvault init                        # make this directory the vault root
agvault refresh                     # register and update the files under it
agvault tag images/cat.png images/dog.png -t favorite   # tag several files at once
agvault tag images/cat.png -t cat
agvault search -t favorite -t cat   # print absolute paths of files with both tags
agvault search -q image             # find files whose relative path or tag contains "image"
agvault untag images/cat.png -t cat
agvault tags                        # list tags with file counts (--used leaves out tags with 0 files)
agvault delete-tag -t cat           # delete a tag you no longer use from the list as well
```

The directory where you ran `agvault init` is called the **vault root**.

- By default, commands operate on the vault that the current directory belongs to (agvault
  searches from the current directory up through its parents). To work from elsewhere, add
  `--vault <vault root>`.
- The database is stored in `.agvault/vault.db` under the vault root. You can move or copy the
  whole vault root directory and keep using its tags.
- Relative paths are resolved from the current directory, not from the vault root.
- Files in hidden directories, symbolic links, and files that belong to another vault inside this
  one are not managed.
- Only files known as of the last `refresh` can be found. Run `refresh` right after `init`, and
  after you add, edit, move, or delete files.
- When `tag` adds a tag that is not in the vault yet, it prints `created: <tag>`. This helps you
  notice typos and variant spellings.
- `untag` removes tags from the files you specify, while `delete-tag` deletes the tags themselves
  from the vault. Deleting a tag that is still on a file requires `--force`. Deleted tags cannot be
  restored.
- `-q` is case-insensitive and also matches directory names.
- `--json` prints results as JSON, one object per line. Each command's `--help` lists the fields.
- Exit codes: 0 for success, 1 for a runtime error, 2 for a usage error. A search with no
  results also returns 0.

## How tags are carried over

- Files with the same content share tags. Moved or renamed files keep their tags after the next
  `refresh`.
- If you edit a file at the same path, the next `refresh` copies its tags to the new content
  and prints `inherited:`. Overwriting it with an unrelated file looks the same, so tags are
  copied then too.
- If you both edit and rename a file before a `refresh`, its tags are not carried over. Tagged
  files that were lost track of are printed as `missing:`, so you can tag the
  new files again if needed.
- In a synced directory such as iCloud, writing from several devices at once can corrupt the database.

## License

[MIT](https://github.com/tettekai/agvault/blob/main/LICENSE)
