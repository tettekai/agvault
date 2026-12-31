// Package cli は、agvault のコマンドラインを組み立てる。
package cli

import (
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
	root.CompletionOptions.HiddenDefaultCmd = true
	root.AddCommand(a.initCommand(), a.refreshCommand(), a.tagCommand(), a.searchCommand())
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
			fmt.Fprintf(cmd.OutOrStdout(), "added=%d changed=%d unchanged=%d removed=%d\n",
				changes.Added, changes.Changed, changes.Unchanged, changes.Removed)
			printTagChanges(cmd.OutOrStdout(), changes)
			return nil
		}),
	}
}

func (a *app) tagCommand() *cobra.Command {
	var tags []string
	cmd := &cobra.Command{
		Use:   "tag <file> -t <tag>",
		Short: "Add tags to a file",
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
			tagged, changes, err := v.Tag(args[0], tags)
			if err != nil {
				return err
			}
			printTagChanges(cmd.OutOrStdout(), changes)
			printTagged(cmd.OutOrStdout(), "tagged", *tagged)
			return nil
		}),
	}
	cmd.Flags().StringArrayVarP(&tags, "tag", "t", nil, "tag to add (repeatable)")
	return cmd
}

func (a *app) searchCommand() *cobra.Command {
	var tags []string
	cmd := &cobra.Command{
		Use:   "search -t <tag>",
		Short: "Print the paths of files that have all the given tags",
		Args:  cobra.NoArgs,
		RunE: a.run(func(cmd *cobra.Command, _ []string) error {
			if len(tags) == 0 {
				return usageError{errors.New("at least one -t/--tag is required")}
			}
			v, err := a.open()
			if err != nil {
				return err
			}
			defer v.Close()
			paths, err := v.SearchByTags(tags)
			if err != nil {
				return err
			}
			for _, p := range paths {
				fmt.Fprintln(cmd.OutOrStdout(), p)
			}
			return nil
		}),
	}
	cmd.Flags().StringArrayVarP(&tags, "tag", "t", nil, "tag to match (repeatable; files must have all of them)")
	return cmd
}

// printTagChanges は、引き継いだタグと、見失ったタグ付きファイルを表示する。
func printTagChanges(w io.Writer, changes *vault.Changes) {
	for _, t := range changes.Inherited {
		printTagged(w, "inherited", t)
	}
	for _, t := range changes.Missing {
		printTagged(w, "missing", t)
	}
}

func printTagged(w io.Writer, label string, t vault.TaggedPath) {
	fmt.Fprintf(w, "%s: %s [%s]\n", label, t.Path, strings.Join(t.Tags, ", "))
}
