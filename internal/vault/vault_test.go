package vault

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"
)

// newVault は、テスト用の Vault を作って開く。
func newVault(t *testing.T) *Vault {
	t.Helper()
	dir := t.TempDir()
	if _, created, err := Init(dir); err != nil || !created {
		t.Fatalf("Init: created=%v err=%v", created, err)
	}
	return openVault(t, dir)
}

func openVault(t *testing.T, dir string) *Vault {
	t.Helper()
	v, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	return v
}

func write(t *testing.T, v *Vault, rel, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(v.abs(rel)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(v.abs(rel), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func rename(t *testing.T, v *Vault, from, to string) {
	t.Helper()
	if err := os.Rename(v.abs(from), v.abs(to)); err != nil {
		t.Fatal(err)
	}
}

func refresh(t *testing.T, v *Vault) *Changes {
	t.Helper()
	c, err := v.Refresh(v.root)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func tag(t *testing.T, v *Vault, rel string, tags ...string) {
	t.Helper()
	if _, _, err := v.Tag([]string{v.abs(rel)}, tags); err != nil {
		t.Fatal(err)
	}
}

// wantSearch は、タグ検索の結果を Vault ルートからの相対パスで確かめる。
func wantSearch(t *testing.T, v *Vault, tag string, want ...string) {
	t.Helper()
	wantQuery(t, v, Query{Tags: []string{tag}}, want...)
}

func wantQuery(t *testing.T, v *Vault, q Query, want ...string) {
	t.Helper()
	files, err := v.Search(q)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		if f.Path != v.abs(f.RelPath) {
			t.Errorf("Path = %s, want %s", f.Path, v.abs(f.RelPath))
		}
		got = append(got, f.RelPath)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("search %+v = %q, want %q", q, got, want)
	}
}

func wantCounts(t *testing.T, c *Changes, added, changed, unchanged, removed int) {
	t.Helper()
	got := [4]int{c.Added, c.Changed, c.Unchanged, c.Removed}
	if want := [4]int{added, changed, unchanged, removed}; got != want {
		t.Errorf("added/changed/unchanged/removed = %v, want %v", got, want)
	}
}

func TestInitIsIdempotentAndKeepsTags(t *testing.T) {
	v := newVault(t)
	write(t, v, "a.txt", "a")
	tag(t, v, "a.txt", "x")
	if _, created, err := Init(v.root); err != nil || created {
		t.Fatalf("second Init: created=%v err=%v", created, err)
	}
	wantSearch(t, v, "x", "a.txt")
}

func TestFindSearchesUpwardAndPrefersNearest(t *testing.T) {
	outer := newVault(t)
	write(t, outer, "sub/inner/deep/f.txt", "f")
	found, err := Find(outer.abs("sub/inner/deep"))
	if err != nil {
		t.Fatal(err)
	}
	found.Close()
	if found.Root() != outer.root {
		t.Errorf("root = %s, want %s", found.Root(), outer.root)
	}

	if _, _, err := Init(outer.abs("sub/inner")); err != nil {
		t.Fatal(err)
	}
	found, err = Find(outer.abs("sub/inner/deep"))
	if err != nil {
		t.Fatal(err)
	}
	found.Close()
	if found.Root() != outer.abs("sub/inner") {
		t.Errorf("root = %s, want the nearest vault", found.Root())
	}
}

func TestMissingVaultIsNotCreated(t *testing.T) {
	dir := t.TempDir()
	if _, err := Find(dir); !errors.Is(err, ErrNotFound) {
		t.Errorf("Find err = %v, want ErrNotFound", err)
	}
	if _, err := Open(dir); !errors.Is(err, ErrNotFound) {
		t.Errorf("Open err = %v, want ErrNotFound", err)
	}
	if _, err := os.Stat(filepath.Join(dir, dirName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("vault directory was created: %v", err)
	}
}

func TestOpenRejectsNewerSchema(t *testing.T) {
	v := newVault(t)
	if _, err := v.db.Exec("PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(v.root); err == nil {
		t.Error("Open accepted a newer schema")
	}
}

func TestRootWithSpecialCharacters(t *testing.T) {
	name := "a#b%20 日本"
	if runtime.GOOS != "windows" {
		name += "?c" // Windows では使えない文字
	}
	dir := filepath.Join(t.TempDir(), name)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Init(dir); err != nil {
		t.Fatal(err)
	}
	v := openVault(t, dir)
	write(t, v, "x.txt", "x")
	tag(t, v, "x.txt", "ok")
	wantSearch(t, v, "ok", "x.txt")
	if _, err := os.Stat(filepath.Join(dir, dirName, dbName)); err != nil {
		t.Error(err)
	}
}

func TestVaultCanBeMoved(t *testing.T) {
	parent := t.TempDir()
	from, to := filepath.Join(parent, "from"), filepath.Join(parent, "to")
	if err := os.Mkdir(from, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Init(from); err != nil {
		t.Fatal(err)
	}
	v, err := Open(from)
	if err != nil {
		t.Fatal(err)
	}
	write(t, v, "sub/a.txt", "a")
	tag(t, v, "sub/a.txt", "x")
	v.Close()
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	moved := openVault(t, to)
	wantSearch(t, moved, "x", "sub/a.txt")
	wantCounts(t, refresh(t, moved), 0, 0, 1, 0)
}

func TestRefreshCounts(t *testing.T) {
	v := newVault(t)
	write(t, v, "a.txt", "a")
	write(t, v, "sub/b.txt", "b")
	wantCounts(t, refresh(t, v), 2, 0, 0, 0)
	wantCounts(t, refresh(t, v), 0, 0, 2, 0)
	write(t, v, "a.txt", "edited")
	if err := os.Remove(v.abs("sub/b.txt")); err != nil {
		t.Fatal(err)
	}
	wantCounts(t, refresh(t, v), 0, 1, 0, 1)
}

func TestRefreshOnlyTouchesGivenPath(t *testing.T) {
	v := newVault(t)
	for _, rel := range []string{"sub/a.txt", "sub_2/b.txt", "c.txt"} {
		write(t, v, rel, rel)
		tag(t, v, rel, "x")
		if err := os.Remove(v.abs(rel)); err != nil {
			t.Fatal(err)
		}
	}
	c, err := v.Refresh(v.abs("sub"))
	if err != nil {
		t.Fatal(err)
	}
	wantCounts(t, c, 0, 0, 0, 1)
	wantSearch(t, v, "x", "c.txt", "sub_2/b.txt")
}

func TestTagsFollowContent(t *testing.T) {
	t.Run("rename", func(t *testing.T) {
		v := newVault(t)
		write(t, v, "a.txt", "a")
		tag(t, v, "a.txt", "x")
		rename(t, v, "a.txt", "b.txt")
		if c := refresh(t, v); len(c.Missing) != 0 {
			t.Errorf("Missing = %v, want none", c.Missing)
		}
		wantSearch(t, v, "x", "b.txt")
	})
	t.Run("copies share tags", func(t *testing.T) {
		v := newVault(t)
		write(t, v, "a.txt", "same")
		write(t, v, "b.txt", "same")
		refresh(t, v)
		tag(t, v, "a.txt", "x")
		wantSearch(t, v, "x", "a.txt", "b.txt")
	})
	t.Run("restored file", func(t *testing.T) {
		v := newVault(t)
		write(t, v, "a.txt", "a")
		tag(t, v, "a.txt", "x")
		if err := os.Remove(v.abs("a.txt")); err != nil {
			t.Fatal(err)
		}
		want := []File{v.file("a.txt", []string{"x"})}
		if c := refresh(t, v); !reflect.DeepEqual(c.Missing, want) {
			t.Errorf("Missing = %v, want %v", c.Missing, want)
		}
		wantSearch(t, v, "x")
		write(t, v, "again.txt", "a")
		refresh(t, v)
		wantSearch(t, v, "x", "again.txt")
	})
}

func TestEditedFileInheritsTags(t *testing.T) {
	v := newVault(t)
	write(t, v, "a.txt", "a")
	tag(t, v, "a.txt", "x")
	write(t, v, "a.txt", "edited")
	c := refresh(t, v)
	want := []File{v.file("a.txt", []string{"x"})}
	if !reflect.DeepEqual(c.Inherited, want) || len(c.Missing) != 0 {
		t.Errorf("Inherited = %v, Missing = %v; want %v and none", c.Inherited, c.Missing, want)
	}
	wantSearch(t, v, "x", "a.txt")
}

func TestTagInheritsAfterUnrefreshedEdit(t *testing.T) {
	v := newVault(t)
	write(t, v, "a.txt", "a")
	tag(t, v, "a.txt", "x")
	write(t, v, "a.txt", "edited")
	got, _, err := v.Tag([]string{v.abs("a.txt")}, []string{"y"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"x", "y"}; !reflect.DeepEqual(got[0].Tags, want) {
		t.Errorf("tags = %v, want %v", got[0].Tags, want)
	}
}

func TestSwappedNamesDoNotMixTags(t *testing.T) {
	v := newVault(t)
	write(t, v, "a.txt", "content a")
	write(t, v, "b.txt", "content bb")
	tag(t, v, "a.txt", "tag-a")
	tag(t, v, "b.txt", "tag-b")
	rename(t, v, "a.txt", "tmp")
	rename(t, v, "b.txt", "a.txt")
	rename(t, v, "tmp", "b.txt")
	c := refresh(t, v)
	if len(c.Inherited) != 0 || len(c.Missing) != 0 {
		t.Errorf("Inherited = %v, Missing = %v, want none", c.Inherited, c.Missing)
	}
	wantSearch(t, v, "tag-a", "b.txt")
	wantSearch(t, v, "tag-b", "a.txt")
}

func TestOverwriteWithKnownContentReportsMissing(t *testing.T) {
	v := newVault(t)
	write(t, v, "a.txt", "content a")
	write(t, v, "b.txt", "content bb")
	tag(t, v, "a.txt", "tag-a")
	tag(t, v, "b.txt", "tag-b")
	write(t, v, "a.txt", "content bb")
	c := refresh(t, v)
	want := []File{v.file("a.txt", []string{"tag-a"})}
	if !reflect.DeepEqual(c.Missing, want) {
		t.Errorf("Missing = %v, want %v", c.Missing, want)
	}
	wantSearch(t, v, "tag-b", "a.txt", "b.txt")
}

func TestUnmanagedPaths(t *testing.T) {
	v := newVault(t)
	write(t, v, "ok.txt", "ok")
	write(t, v, ".hidden/h.txt", "h")
	write(t, v, "other/o.txt", "o")
	if _, _, err := Init(v.abs("other")); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "out.txt")
	if err := os.WriteFile(outside, []byte("out"), 0o644); err != nil {
		t.Fatal(err)
	}
	rejected := []string{v.abs(".hidden/h.txt"), v.abs("other/o.txt"), v.abs(".agvault/vault.db"), outside, v.root, v.abs("none.txt")}
	if err := os.Symlink(v.abs("ok.txt"), v.abs("link.txt")); err == nil {
		rejected = append(rejected, v.abs("link.txt"))
	} else if runtime.GOOS != "windows" {
		t.Fatal(err)
	}

	wantCounts(t, refresh(t, v), 1, 0, 0, 0)
	for _, p := range rejected {
		if _, _, err := v.Tag([]string{p}, []string{"x"}); err == nil {
			t.Errorf("Tag(%s) succeeded, want an error", p)
		}
	}
	wantCounts(t, refresh(t, v), 0, 0, 1, 0)
}

func TestRefreshErrorChangesNothing(t *testing.T) {
	v := newVault(t)
	write(t, v, "sub/a.txt", "a")
	tag(t, v, "sub/a.txt", "x")
	if _, err := v.Refresh(v.abs("none")); err == nil {
		t.Error("Refresh of a missing path succeeded")
	}
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		if err := os.Chmod(v.abs("sub"), 0); err != nil {
			t.Fatal(err)
		}
		_, err := v.Refresh(v.root)
		if chmodErr := os.Chmod(v.abs("sub"), 0o755); chmodErr != nil {
			t.Fatal(chmodErr)
		}
		if err == nil {
			t.Error("Refresh of an unreadable directory succeeded")
		}
	}
	wantSearch(t, v, "x", "sub/a.txt")
}

func TestTagNames(t *testing.T) {
	v := newVault(t)
	write(t, v, "a.txt", "a")
	// か + 結合用濁点（NFD）で付け、合成済みの「が」で探す
	tag(t, v, "a.txt", " Favorite ", "か\u3099ぞう")
	wantSearch(t, v, "FAVORITE", "a.txt")
	wantSearch(t, v, "がぞう", "a.txt")
	for _, name := range []string{"", "  ", "a\nb"} {
		if _, _, err := v.Tag([]string{v.abs("a.txt")}, []string{name}); !errors.Is(err, ErrInvalidTag) {
			t.Errorf("Tag(%q) err = %v, want ErrInvalidTag", name, err)
		}
	}
}

func TestSearchRequiresAllTags(t *testing.T) {
	v := newVault(t)
	write(t, v, "a.txt", "a")
	write(t, v, "b.txt", "b")
	tag(t, v, "a.txt", "x", "y")
	tag(t, v, "b.txt", "x")
	wantQuery(t, v, Query{Tags: []string{"x", "y"}}, "a.txt")
	wantQuery(t, v, Query{Tags: []string{"x"}}, "a.txt", "b.txt")
}

func TestSearchText(t *testing.T) {
	v := newVault(t)
	write(t, v, "画像/Cat.png", "cat")
	write(t, v, "か\u3099ぞう.txt", "nfd")
	write(t, v, "note.txt", "note")
	write(t, v, "100%_a.txt", "wildcard")
	refresh(t, v)
	tag(t, v, "note.txt", "動物")
	wantQuery(t, v, Query{Text: "画像"}, "画像/Cat.png")
	wantQuery(t, v, Query{Text: "cAT"}, "画像/Cat.png")
	wantQuery(t, v, Query{Text: "がぞ"}, "か\u3099ぞう.txt")
	wantQuery(t, v, Query{Text: "動"}, "note.txt")
	wantQuery(t, v, Query{Text: "%_"}, "100%_a.txt")
	wantQuery(t, v, Query{Text: "txt", Tags: []string{"動物"}}, "note.txt")
	// Vault ルートより上のディレクトリ名には一致しない
	wantQuery(t, v, Query{Text: filepath.Base(v.root)})
}

func TestUntag(t *testing.T) {
	v := newVault(t)
	write(t, v, "a.txt", "same")
	write(t, v, "copy.txt", "same")
	refresh(t, v)
	tag(t, v, "a.txt", "x", "y")
	got, _, err := v.Untag([]string{v.abs("a.txt")}, []string{"X", "none"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []File{v.file("a.txt", []string{"y"})}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	wantSearch(t, v, "x")
	wantSearch(t, v, "y", "a.txt", "copy.txt")
}

func TestTagSeveralFiles(t *testing.T) {
	v := newVault(t)
	write(t, v, "b.txt", "b")
	write(t, v, "a.txt", "a")
	paths := []string{v.abs("b.txt"), v.abs("a.txt"), v.abs("b.txt")}
	got, _, err := v.Tag(paths, []string{"x"})
	if err != nil {
		t.Fatal(err)
	}
	want := []File{v.file("b.txt", []string{"x"}), v.file("a.txt", []string{"x"})}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// 1 つでも扱えなければ、ほかのファイルにも付けない
	if _, _, err := v.Tag([]string{v.abs("a.txt"), v.abs("none.txt")}, []string{"y"}); err == nil {
		t.Error("Tag with a missing file succeeded")
	}
	wantSearch(t, v, "y")
	if _, _, err := v.Untag(paths, []string{"x"}); err != nil {
		t.Fatal(err)
	}
	wantSearch(t, v, "x")
}

func TestTagsCountsExistingFiles(t *testing.T) {
	v := newVault(t)
	write(t, v, "a.txt", "a")
	write(t, v, "b.txt", "b")
	write(t, v, "gone.txt", "gone")
	tag(t, v, "a.txt", "y", "x")
	tag(t, v, "b.txt", "x")
	tag(t, v, "gone.txt", "z")
	if err := os.Remove(v.abs("gone.txt")); err != nil {
		t.Fatal(err)
	}
	refresh(t, v)
	if _, _, err := v.Untag([]string{v.abs("a.txt")}, []string{"y"}); err != nil {
		t.Fatal(err)
	}
	used := []TagCount{{"x", 2}}
	for usedOnly, want := range map[bool][]TagCount{
		false: append(used, TagCount{"y", 0}, TagCount{"z", 0}),
		true:  used,
	} {
		got, err := v.Tags(usedOnly)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("usedOnly=%v: got %v, want %v", usedOnly, got, want)
		}
	}
}

func TestTagReportsCreatedTags(t *testing.T) {
	v := newVault(t)
	write(t, v, "a.txt", "a")
	write(t, v, "b.txt", "b")
	paths := []string{v.abs("a.txt"), v.abs("b.txt")}
	wantCreated := func(names []string, want ...string) {
		t.Helper()
		_, changes, err := v.Tag(paths, names)
		if err != nil {
			t.Fatal(err)
		}
		if got := changes.CreatedTags; len(got) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got, want)) {
			t.Errorf("CreatedTags = %v, want %v", got, want)
		}
	}

	// 複数のファイルに付けても、表記だけが違う指定を重ねても、1 回だけ数える
	wantCreated([]string{"y", "X", "x"}, "y", "x")
	wantCreated([]string{"x", "z"}, "z")

	// 0 件になったタグは残っているので、新しいタグとみなさない
	if _, _, err := v.Untag(paths, []string{"x"}); err != nil {
		t.Fatal(err)
	}
	wantCreated([]string{"x"})
	if _, err := v.DeleteTags([]string{"x"}, true); err != nil {
		t.Fatal(err)
	}
	wantCreated([]string{"x"}, "x")
}

func TestDeleteTags(t *testing.T) {
	v := newVault(t)
	write(t, v, "a.txt", "same")
	write(t, v, "copy.txt", "same")
	write(t, v, "gone.txt", "gone")
	refresh(t, v)
	tag(t, v, "a.txt", "keep", "used", "unused")
	tag(t, v, "gone.txt", "missing")
	if _, _, err := v.Untag([]string{v.abs("a.txt")}, []string{"unused"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(v.abs("gone.txt")); err != nil {
		t.Fatal(err)
	}
	refresh(t, v)
	wantTags := func(want ...TagCount) {
		t.Helper()
		got, err := v.Tags(false)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Tags = %v, want %v", got, want)
		}
	}

	// 1 つでも使われていれば、使われていないタグも削除しない
	if _, err := v.DeleteTags([]string{"unused", "used"}, false); !errors.Is(err, ErrTagInUse) {
		t.Errorf("err = %v, want ErrTagInUse", err)
	}
	wantTags(TagCount{"keep", 2}, TagCount{"missing", 0}, TagCount{"unused", 0}, TagCount{"used", 2})

	got, err := v.DeleteTags([]string{"Unused", "none", "unused", "missing"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []DeletedTag{{"unused", true, 0}, {"none", false, 0}, {"missing", true, 0}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	got, err = v.DeleteTags([]string{"used"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if want := []DeletedTag{{"used", true, 2}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	wantTags(TagCount{"keep", 2})
	wantSearch(t, v, "keep", "a.txt", "copy.txt")

	// 削除したタグは、同じ名前で付け直しても、以前のファイルには戻らない
	write(t, v, "new.txt", "new")
	tag(t, v, "new.txt", "used")
	wantSearch(t, v, "used", "new.txt")
}

func TestConcurrentTags(t *testing.T) {
	v := newVault(t)
	write(t, v, "a.txt", "a")
	const n = 20
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Go(func() {
			// 別プロセスを模して、接続を分ける
			other, err := Open(v.root)
			if err == nil {
				defer other.Close()
				_, _, err = other.Tag([]string{v.abs("a.txt")}, []string{"t" + string(rune('a'+i))})
			}
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	for i := range n {
		wantSearch(t, v, "t"+string(rune('a'+i)), "a.txt")
	}
}
