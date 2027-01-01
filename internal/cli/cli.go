// Package cli は、agvault のコマンドラインを組み立てる。
package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/tettekai/agvault/internal/vault"
)

// 終了コード。検索結果が 0 件でも exitOK を返す。
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

// Version は、リリースのビルド時に -ldflags で埋め込む。
var Version = "dev"

// usageError は、使い方の誤りを表す。
type usageError struct{ error }

// app は、1 回の実行で共有する状態を表す。
type app struct {
	vaultDir string
	json     bool
	started  bool // コマンド本体まで進んだか。進む前のエラーは使い方の誤りとみなす
}

// Execute は、引数を解釈して実行し、終了コードを返す。
func Execute(args []string, stdout, stderr io.Writer) int {
	a := &app{}
	root := a.rootCommand()
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	cmd, err := root.ExecuteC()
	if err == nil {
		return exitOK
	}
	fmt.Fprintln(stderr, "error:", err)
	var usage usageError
	if !a.started || errors.As(err, &usage) || errors.Is(err, vault.ErrInvalidTag) {
		fmt.Fprintf(stderr, "Run '%s --help' for usage.\n", cmd.CommandPath())
		return exitUsage
	}
	return exitError
}

func (a *app) rootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "agvault",
		Short: "Tag files by content and find them later",
		Long: `Tag files by content and find them later.

Start with 'agvault init' in the directory you want to manage, then run
'agvault refresh' to register its files. Run refresh again whenever files are
added, edited, moved, or deleted: search and tags only know the state as of the
last refresh.

Tags belong to a file's content, so they survive moves and renames, and
identical copies share them. Files edited at the same path keep their tags, but
files both edited and renamed between two refreshes lose them.

Files in hidden directories, symbolic links, and files in another vault inside
this one are not managed.`,
		Version:       Version,
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	root.PersistentFlags().StringVar(&a.vaultDir, "vault", "", "vault root (default: search upward from the current directory)")
	root.PersistentFlags().BoolVar(&a.json, "json", false, "print results as JSON, one object per line")
	root.CompletionOptions.HiddenDefaultCmd = true
	root.AddCommand(a.initCommand(), a.refreshCommand(), a.tagCommand(), a.untagCommand(),
		a.searchCommand(), a.tagsCommand(), a.deleteTagCommand())
	return root
}

// run は、コマンド本体を RunE の形に包み、本体まで進んだことを記録する。
func (a *app) run(body func(cmd *cobra.Command, args []string) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		a.started = true
		return body(cmd, args)
	}
}

// open は、--vault の指定か、カレントからの探索で Vault を開く。
func (a *app) open() (*vault.Vault, error) {
	if a.vaultDir != "" {
		return vault.Open(a.vaultDir)
	}
	return vault.Find(".")
}

func (a *app) initCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "init [directory]",
		Short: "Create a vault in the directory (default: current directory)",
		Long: `Create a vault in the directory (default: current directory).

This does not register any files. Run 'agvault refresh' next.
With --json, prints {"root", "created"}.`,
		Args: cobra.MaximumNArgs(1),
		RunE: a.run(func(cmd *cobra.Command, args []string) error {
			if a.vaultDir != "" {
				return usageError{errors.New("init does not accept --vault; pass the directory as an argument")}
			}
			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}
			root, created, err := vault.Init(dir)
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), struct {
					Root    string `json:"root"`
					Created bool   `json:"created"`
				}{root, created})
			}
			if created {
				fmt.Fprintf(cmd.OutOrStdout(), "initialized vault: %s\n", root)
				fmt.Fprintln(cmd.OutOrStdout(), "next: run 'agvault refresh' to register files")
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "vault already exists: %s\n", root)
			}
			return nil
		}),
	}
}

func (a *app) refreshCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "refresh [path]",
		Short: "Sync the vault with files on disk (default: the whole vault)",
		Long: `Sync the vault with files on disk (default: the whole vault).

Prints the number of files added, changed, unchanged, and removed. A moved file
counts as one added and one removed, and keeps its tags. Also prints:

  inherited: a file was edited, and its tags were copied to the new content
  missing:   a tagged file was not found, for example because it was deleted,
             or both edited and renamed; tag the new file again if needed

If anything cannot be read, nothing is changed.
With --json, prints {"added", "changed", "unchanged", "removed", "inherited",
"missing"}.`,
		Args: cobra.MaximumNArgs(1),
		RunE: a.run(func(cmd *cobra.Command, args []string) error {
			v, err := a.open()
			if err != nil {
				return err
			}
			defer v.Close()
			path := v.Root()
			if len(args) == 1 {
				path = args[0]
			}
			changes, err := v.Refresh(path)
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), changes)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "added=%d changed=%d unchanged=%d removed=%d\n",
				changes.Added, changes.Changed, changes.Unchanged, changes.Removed)
			printTagChanges(cmd.OutOrStdout(), changes)
			return nil
		}),
	}
}

func (a *app) tagCommand() *cobra.Command {
	return a.updateTagsCommand("tag", "Add tags to files", `
Tags that did not exist in the vault are created and printed as "created:", so
that a typo or a variant spelling can be noticed. Tags that 'agvault tags' lists
with 0 files already exist.
With --json, prints {"path", "rel_path", "tags", "created_tags", "inherited",
"missing"} per file. created_tags is the same for every file.`, "tagged", (*vault.Vault).Tag)
}

func (a *app) untagCommand() *cobra.Command {
	return a.updateTagsCommand("untag", "Remove tags from files", `
With --json, prints {"path", "rel_path", "tags", "inherited", "missing"} per file.`, "untagged", (*vault.Vault).Untag)
}

// updateTagsCommand は、ファイルのタグを変えるコマンドを作る。details は、共通のヘルプに続ける説明。
func (a *app) updateTagsCommand(name, short, details, label string,
	update func(v *vault.Vault, paths, tags []string) ([]vault.File, *vault.Changes, error)) *cobra.Command {
	var tags []string
	cmd := &cobra.Command{
		Use:   name + " <file>... -t <tag>",
		Short: short,
		Long: short + `.

Prints each file with all its tags after the change. Files not registered yet
are registered. Identical copies of a file share tags, so they change together.
If any file cannot be processed, nothing is changed.` + details,
		Args: cobra.MinimumNArgs(1),
		RunE: a.run(func(cmd *cobra.Command, args []string) error {
			if len(tags) == 0 {
				return usageError{errors.New("at least one -t/--tag is required")}
			}
			v, err := a.open()
			if err != nil {
				return err
			}
			defer v.Close()
			files, changes, err := update(v, args, tags)
			if err != nil {
				return err
			}
			if a.json {
				for _, f := range files {
					if err := printJSON(cmd.OutOrStdout(), struct {
						vault.File
						// タグを作らない untag では nil なので、項目ごと省かれる
						CreatedTags []string     `json:"created_tags,omitzero"`
						Inherited   []vault.File `json:"inherited"`
						Missing     []vault.File `json:"missing"`
					}{f, changes.CreatedTags, samePath(changes.Inherited, f), samePath(changes.Missing, f)}); err != nil {
						return err
					}
				}
				return nil
			}
			printTagChanges(cmd.OutOrStdout(), changes)
			for _, tag := range changes.CreatedTags {
				fmt.Fprintf(cmd.OutOrStdout(), "created: %s\n", tag)
			}
			for _, f := range files {
				printFile(cmd.OutOrStdout(), label, f)
			}
			return nil
		}),
	}
	cmd.Flags().StringArrayVarP(&tags, "tag", "t", nil, "tag name (repeatable)")
	return cmd
}

func (a *app) searchCommand() *cobra.Command {
	var q vault.Query
	cmd := &cobra.Command{
		Use:   "search [-t <tag>] [-q <text>]",
		Short: "Print the paths of files that match all the conditions",
		Long: `Print the paths of files that match all the conditions. At least one condition
is required.

Only files registered by the last refresh are searched. Results may include
files that were moved or deleted since then.
With --json, prints {"path", "rel_path", "tags"} per file.`,
		Args: cobra.NoArgs,
		RunE: a.run(func(cmd *cobra.Command, _ []string) error {
			if len(q.Tags) == 0 && q.Text == "" {
				return usageError{errors.New("at least one of -t/--tag or -q/--query is required")}
			}
			v, err := a.open()
			if err != nil {
				return err
			}
			defer v.Close()
			files, err := v.Search(q)
			if err != nil {
				return err
			}
			for _, f := range files {
				if a.json {
					err = printJSON(cmd.OutOrStdout(), f)
				} else {
					_, err = fmt.Fprintln(cmd.OutOrStdout(), f.Path)
				}
				if err != nil {
					return err
				}
			}
			return nil
		}),
	}
	cmd.Flags().StringArrayVarP(&q.Tags, "tag", "t", nil, "tag to match (repeatable; files must have all of them)")
	cmd.Flags().StringVarP(&q.Text, "query", "q", "", "text contained in a tag name or the path from the vault root, directories included (case-insensitive)")
	return cmd
}

func (a *app) tagsCommand() *cobra.Command {
	var usedOnly bool
	cmd := &cobra.Command{
		Use:   "tags",
		Short: "List tags with the number of files",
		Long: `List tags with the number of files, as of the last refresh.
Tags that no file has any more are listed with 0; use --used to leave them out,
or 'agvault delete-tag' to delete them.

With --json, prints {"tag", "count"} per tag.`,
		Args: cobra.NoArgs,
		RunE: a.run(func(cmd *cobra.Command, _ []string) error {
			v, err := a.open()
			if err != nil {
				return err
			}
			defer v.Close()
			counts, err := v.Tags(usedOnly)
			if err != nil {
				return err
			}
			for _, c := range counts {
				if a.json {
					err = printJSON(cmd.OutOrStdout(), c)
				} else {
					_, err = fmt.Fprintf(cmd.OutOrStdout(), "%d\t%s\n", c.Count, c.Tag)
				}
				if err != nil {
					return err
				}
			}
			return nil
		}),
	}
	cmd.Flags().BoolVar(&usedOnly, "used", false, "list only tags that at least one file has")
	return cmd
}

func (a *app) deleteTagCommand() *cobra.Command {
	var tags []string
	var force bool
	cmd := &cobra.Command{
		Use:   "delete-tag -t <tag>",
		Short: "Delete tags from the vault",
		Long: `Delete tags from the vault, so that 'agvault tags' no longer lists them. The
files themselves are not touched. To remove a tag from some files only, use
'agvault untag'.

If any of the tags is on a file as of the last refresh, nothing is changed
unless --force is given. Deleting cannot be undone: a tagged file that is
missing now will not get the tag back when it returns.

A tag that does not exist is reported as "not found" and is not an error.
With --json, prints {"tag", "deleted", "count"} per tag, where count is the
number of files that had the tag.`,
		Args: cobra.NoArgs,
		RunE: a.run(func(cmd *cobra.Command, _ []string) error {
			if len(tags) == 0 {
				return usageError{errors.New("at least one -t/--tag is required")}
			}
			v, err := a.open()
			if err != nil {
				return err
			}
			defer v.Close()
			results, err := v.DeleteTags(tags, force)
			if errors.Is(err, vault.ErrTagInUse) {
				return fmt.Errorf("%w; nothing was deleted, use --force to delete anyway", err)
			}
			if err != nil {
				return err
			}
			for _, r := range results {
				switch {
				case a.json:
					err = printJSON(cmd.OutOrStdout(), r)
				case r.Deleted:
					_, err = fmt.Fprintf(cmd.OutOrStdout(), "deleted: %s (files: %d)\n", r.Tag, r.Count)
				default:
					_, err = fmt.Fprintf(cmd.OutOrStdout(), "not found: %s\n", r.Tag)
				}
				if err != nil {
					return err
				}
			}
			return nil
		}),
	}
	cmd.Flags().StringArrayVarP(&tags, "tag", "t", nil, "tag to delete (repeatable)")
	cmd.Flags().BoolVar(&force, "force", false, "delete tags even if files have them")
	return cmd
}

// samePath は、files のうち target と同じパスのものを返す。
func samePath(files []vault.File, target vault.File) []vault.File {
	same := []vault.File{} // JSON で null にならないよう、空のスライスにしておく
	for _, f := range files {
		if f.RelPath == target.RelPath {
			same = append(same, f)
		}
	}
	return same
}

// printJSON は、値を 1 行の JSON で書く。
func printJSON(w io.Writer, value any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false) // パスの & や < をそのまま読めるようにする
	return enc.Encode(value)
}

// printTagChanges は、引き継いだタグと、見失ったタグ付きファイルを表示する。
func printTagChanges(w io.Writer, changes *vault.Changes) {
	for _, f := range changes.Inherited {
		printFile(w, "inherited", f)
	}
	for _, f := range changes.Missing {
		printFile(w, "missing", f)
	}
}

func printFile(w io.Writer, label string, f vault.File) {
	fmt.Fprintf(w, "%s: %s [%s]\n", label, f.Path, strings.Join(f.Tags, ", "))
}
