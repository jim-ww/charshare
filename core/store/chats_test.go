package store_test

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charshare/core/data"
	"charshare/core/jsonx"
	"charshare/core/store"
	"charshare/core/vault"
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func openData(t *testing.T, dir, passphrase string) (*store.File, *vault.Vault, *data.Data) {
	t.Helper()
	f := must(store.OpenFile(dir))
	v := must(vault.Open(f, vault.NativeKDF))
	if passphrase != "" {
		if err := v.Unlock(passphrase); err != nil {
			t.Fatal(err)
		}
	}
	return f, v, data.New(v)
}

func allChats(d *data.Data) string {
	chats, damaged, err := d.Chats()
	if err != nil {
		return err.Error()
	}
	return string(must(jsonx.Marshal(chats))) + fmt.Sprint(damaged)
}

// Converting the chats of an older version must be all or nothing, and so must
// changes that touch several documents.
func TestChatsSurviveACrashAnywhere(t *testing.T) {
	old := `{"b":{"id":"b","messages":[{"id":"m","role":"user","content":"` + strings.Repeat("long ", 9000) + `"},{"id":"n","parent_id":"m","role":"user","content":"x"}],"root_id":"m","active_child":{"m":"n"},"later":1},"a":{"id":"a","messages":[]},"bad":{"id":"bad","messages":3}}`
	crash := errors.New("crash")
	for _, passphrase := range []string{"", "secret"} {
		var want, edited string
		for step := 0; ; step++ {
			dir := t.TempDir()
			f, v, d := openData(t, dir, "")
			if err := v.Set(data.OldChatsKey, jsontext.Value(old)); err != nil {
				t.Fatal(err)
			}
			if passphrase != "" {
				if err := v.Enable(passphrase); err != nil {
					t.Fatal(err)
				}
			}
			n := 0
			f.BeforeStep(func() error {
				if n++; n > step {
					return crash
				}
				return nil
			})
			_, _, listErr := d.ChatList()
			_, editErr := d.SetMessage("b", "m", "short")
			f.Close()

			f, v, d = openData(t, dir, passphrase)
			hadOld := must(v.Get(data.OldChatsKey, new(jsontext.Value)))
			got := allChats(d)
			if want == "" {
				want = got
				if !hadOld || strings.Count(got, `"role"`) != 2 || !strings.HasSuffix(got, "[bad]") {
					t.Fatalf("got %.200s", got)
				}
			}
			if got != want {
				if edited == "" {
					edited = got
				}
				if got != edited || strings.Contains(got, "long long") || !strings.Contains(got, "short") {
					t.Fatalf("crash at step %d (%v, %v): %.200s", step, listErr, editErr, got)
				}
			}
			if editErr == nil && got != edited {
				t.Fatalf("crash at step %d: change lost", step)
			}
			if again := allChats(d); again != got {
				t.Fatal("changed by reading")
			}
			if ok := must(v.Get(data.OldChatsKey, new(jsontext.Value))); ok {
				t.Fatal("old document left")
			}
			f.Close()
			if editErr == nil {
				if text := folder(t, dir); passphrase == "" && strings.Contains(text, "long long") || passphrase != "" && strings.Contains(text, "short") {
					t.Error("text left on the disk")
				}
				if step < 5 {
					t.Error("too few steps")
				}
				break
			}
		}
	}
}

func folder(t *testing.T, dir string) string {
	t.Helper()
	var out strings.Builder
	for _, entry := range must(os.ReadDir(dir)) {
		out.Write(must(os.ReadFile(filepath.Join(dir, entry.Name()))))
	}
	return out.String()
}
