package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// run は、dir をカレントにしてコマンドを実行する。
func run(t *testing.T, dir string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	t.Chdir(dir)
	var out, errOut bytes.Buffer
	code = Execute(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestTagAndSearchFromSubdirectory(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sub, "a.txt")
	if err := os.WriteFile(file, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}

	if code, _, stderr := run(t, root, "init"); code != exitOK {
		t.Fatalf("init: %d %s", code, stderr)
	}
	// 相対パスは、Vault ルートではなくカレントディレクトリが基準
	if code, out, stderr := run(t, sub, "tag", "a.txt", "-t", "Fav", "-t", "猫"); code != exitOK || out != "created: fav\ncreated: 猫\ntagged: "+file+" [fav, 猫]\n" {
		t.Fatalf("tag: %d %q %s", code, out, stderr)
	}
	if code, out, stderr := run(t, sub, "tag", "a.txt", "-t", "fav"); code != exitOK || out != "tagged: "+file+" [fav, 猫]\n" {
		t.Fatalf("tag again: %d %q %s", code, out, stderr)
	}
	// パスを省略した refresh は、サブディレクトリからでも Vault ルート全体が対象
	if code, out, _ := run(t, sub, "refresh"); code != exitOK || out != "added=0 changed=0 unchanged=1 removed=0\n" {
		t.Errorf("refresh: %d %q", code, out)
	}
	if code, out, _ := run(t, t.TempDir(), "--vault", root, "search", "-t", "fav"); code != exitOK || out != file+"\n" {
		t.Errorf("search: %d %q", code, out)
	}
	if code, out, _ := run(t, root, "search", "-t", "none"); code != exitOK || out != "" {
		t.Errorf("empty search: %d %q", code, out)
	}
}

func TestExitCodes(t *testing.T) {
	root := t.TempDir()
	if code, _, _ := run(t, root, "init"); code != exitOK {
		t.Fatal("init failed")
	}
	tests := []struct {
		name string
		args []string
		want int
	}{
		{"help", nil, exitOK},
		{"unknown command", []string{"nope"}, exitUsage},
		{"unknown flag", []string{"search", "--nope"}, exitUsage},
		{"missing argument", []string{"tag", "-t", "x"}, exitUsage},
		{"missing condition", []string{"search"}, exitUsage},
		{"missing tag", []string{"untag", "a.txt"}, exitUsage},
		{"missing tag to delete", []string{"delete-tag"}, exitUsage},
		{"tag to delete without -t", []string{"delete-tag", "x"}, exitUsage},
		{"unknown tag to delete", []string{"delete-tag", "-t", "x"}, exitOK},
		{"empty tag", []string{"search", "-t", ""}, exitUsage},
		{"missing file", []string{"tag", "none.txt", "-t", "x"}, exitError},
		{"missing path", []string{"refresh", "none"}, exitError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, _, stderr := run(t, root, tt.args...)
			if code != tt.want {
				t.Errorf("code = %d, want %d (%s)", code, tt.want, stderr)
			}
			if (code != exitOK) != (stderr != "") {
				t.Errorf("stderr = %q for code %d", stderr, code)
			}
		})
	}
}

func TestUsageErrorPointsToCommandHelp(t *testing.T) {
	_, _, stderr := run(t, t.TempDir(), "search")
	if !strings.Contains(stderr, "'agvault search --help'") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestNoVaultSuggestsInit(t *testing.T) {
	code, _, stderr := run(t, t.TempDir(), "refresh")
	if code != exitError || !strings.Contains(stderr, "agvault init") {
		t.Errorf("code = %d, stderr = %q", code, stderr)
	}
}

func TestJSONOutput(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "a&b.txt")
	if err := os.WriteFile(file, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	pathJSON, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	fileJSON := `"path":` + strings.TrimSuffix(string(pathJSON), `"`) +
		strings.ReplaceAll(string(filepath.Separator), `\`, `\\`) + `a&b.txt","rel_path":"a&b.txt"`
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"init"}, `{"root":` + string(pathJSON) + `,"created":true}`},
		{[]string{"refresh"}, `{"added":1,"changed":0,"unchanged":0,"removed":0,"inherited":[],"missing":[]}`},
		{[]string{"search", "-q", "a&b"}, `{` + fileJSON + `,"tags":[]}`},
		{[]string{"tag", "a&b.txt", "-t", "y", "-t", "x"}, `{` + fileJSON + `,"tags":["x","y"],"created_tags":["y","x"],"inherited":[],"missing":[]}`},
		{[]string{"tag", "a&b.txt", "-t", "x"}, `{` + fileJSON + `,"tags":["x","y"],"created_tags":[],"inherited":[],"missing":[]}`},
		{[]string{"search", "-t", "x"}, `{` + fileJSON + `,"tags":["x","y"]}`},
		{[]string{"untag", "a&b.txt", "-t", "y"}, `{` + fileJSON + `,"tags":["x"],"inherited":[],"missing":[]}`},
		{[]string{"tags"}, `{"tag":"x","count":1}` + "\n" + `{"tag":"y","count":0}`},
		{[]string{"tags", "--used"}, `{"tag":"x","count":1}`},
		{[]string{"delete-tag", "-t", "y", "-t", "none"}, `{"tag":"y","deleted":true,"count":0}` + "\n" + `{"tag":"none","deleted":false,"count":0}`},
		{[]string{"delete-tag", "-t", "x", "--force"}, `{"tag":"x","deleted":true,"count":1}`},
	}
	for _, tt := range tests {
		code, out, stderr := run(t, root, append(tt.args, "--json")...)
		if code != exitOK || out != tt.want+"\n" {
			t.Errorf("%v: code=%d stderr=%q\n got %s want %s", tt.args, code, stderr, out, tt.want)
		}
	}
}

func TestDeleteTagRequiresForceForTagsInUse(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, root, "init")
	run(t, root, "tag", "a.txt", "-t", "x")
	code, out, stderr := run(t, root, "delete-tag", "-t", "x")
	if code != exitError || out != "" || !strings.Contains(stderr, `"x" (files: 1)`) || !strings.Contains(stderr, "--force") {
		t.Errorf("without --force: %d %q %q", code, out, stderr)
	}
	code, out, stderr = run(t, root, "delete-tag", "-t", "X", "-t", "none", "--force")
	if code != exitOK || out != "deleted: x (files: 1)\nnot found: none\n" {
		t.Errorf("with --force: %d %q %q", code, out, stderr)
	}
}
