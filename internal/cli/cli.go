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
	err := root.Execute()
	if err == nil {
		return exitOK
	}
	fmt.Fprintln(stderr, "error:", err)
	var usage usageError
	if !a.started || errors.As(err, &usage) || errors.Is(err, vault.ErrInvalidTag) {
		fmt.Fprintln(stderr, "Run 'agvault --help' for usage.")
		return exitUsage
	}
	return exitError
}

func (a *app) rootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "agvault",
		Short:         "Tag files by content and find them later",
		Version:       Version,
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	root.PersistentFlags().StringVar(&a.vaultDir, "vault", "", "vault root (default: search upward from the current directory)")
	root.PersistentFlags().BoolVar(&a.json, "json", false, "print results as JSON, one object per line")
	root.CompletionOptions.HiddenDefaultCmd = true
	root.AddCommand(a.initCommand(), a.refreshCommand(), a.tagCommand(), a.untagCommand(),
		a.searchCommand(), a.tagsCommand())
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
		Args:  cobra.MaximumNArgs(1),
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
		Args:  cobra.MaximumNArgs(1),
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
	return a.updateTagsCommand("tag", "Add tags to a file", "tagged", (*vault.Vault).Tag)
}

func (a *app) untagCommand() *cobra.Command {
	return a.updateTagsCommand("untag", "Remove tags from a file", "untagged", (*vault.Vault).Untag)
}

// updateTagsCommand は、ファイル 1 つのタグを変えるコマンドを作る。
func (a *app) updateTagsCommand(name, short, label string,
	update func(*vault.Vault, string, []string) (*vault.File, *vault.Changes, error)) *cobra.Command {
	var tags []string
	cmd := &cobra.Command{
		Use:   name + " <file> -t <tag>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: a.run(func(cmd *cobra.Command, args []string) error {
			if len(tags) == 0 {
				return usageError{errors.New("at least one -t/--tag is required")}
			}
			v, err := a.open()
			if err != nil {
				return err
			}
			defer v.Close()
			file, changes, err := update(v, args[0], tags)
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), struct {
					*vault.File
					Inherited []vault.File `json:"inherited"`
					Missing   []vault.File `json:"missing"`
				}{file, changes.Inherited, changes.Missing})
			}
			printTagChanges(cmd.OutOrStdout(), changes)
			printFile(cmd.OutOrStdout(), label, *file)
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
		Args:  cobra.NoArgs,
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
	cmd.Flags().StringVarP(&q.Text, "query", "q", "", "text contained in the path or a tag name")
	return cmd
}

func (a *app) tagsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "tags",
		Short: "List tags with the number of files",
		Args:  cobra.NoArgs,
		RunE: a.run(func(cmd *cobra.Command, _ []string) error {
			v, err := a.open()
			if err != nil {
				return err
			}
			defer v.Close()
			counts, err := v.Tags()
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
