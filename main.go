// agvault は、常駐せずに動作する軽量なファイルタグ付けシステム。
package main

import (
	"os"

	"github.com/tettekai/agvault/internal/cli"
)

func main() {
	os.Exit(cli.Execute(os.Args[1:], os.Stdout, os.Stderr))
}
