//go:build !windows

package native

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"charshare/core/ai"
	"charshare/core/network"
	"charshare/core/store"
)

// TestMain also is the Ollama of the tests, which a script in the archive runs.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_OLLAMA") == "" {
		os.Exit(m.Run())
	}
	switch os.Args[1] {
	case "--version":
	case "serve":
		if os.Getenv("FAKE_OLLAMA") == "broken" {
			fmt.Println("no such GPU")
			os.Exit(1)
		}
		http.HandleFunc("/api/version", func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, os.Getenv("OLLAMA_MODELS"))
		})
		http.ListenAndServe(os.Getenv("OLLAMA_HOST"), nil)
	}
	os.Exit(0)
}

func archive(t *testing.T, script string) []byte {
	var out bytes.Buffer
	compressor, err := zstd.NewWriter(&out)
	if err != nil {
		t.Fatal(err)
	}
	files := tar.NewWriter(compressor)
	files.WriteHeader(&tar.Header{Name: "./bin/ollama", Mode: 0o755, Size: int64(len(script)), Typeflag: tar.TypeReg})
	files.Write([]byte(script))
	files.WriteHeader(&tar.Header{Name: "./lib/ollama/libx.so", Linkname: "libx.so.1", Typeflag: tar.TypeSymlink})
	files.Close()
	compressor.Close()
	return out.Bytes()
}

func freeHost(t *testing.T) string {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

// newOllama installs from a server whose first answer breaks off.
func newOllama(t *testing.T, mode network.Mode) (o *Ollama, ranges *[]string) {
	t.Setenv(store.DirEnv, t.TempDir())
	t.Setenv("FAKE_OLLAMA", "works")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	content := archive(t, "#!/bin/sh\nexec '"+self+"' \"$@\"\n")
	t.Setenv("PATH", t.TempDir())
	ranges = new([]string)
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*ranges = append(*ranges, r.Header.Get("Range"))
		if len(*ranges) == 1 {
			w.Header().Set("Content-Length", fmt.Sprint(len(content)))
			w.Write(content[:len(content)/2])
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(content))
	}))
	t.Cleanup(files.Close)
	hash := sha256.Sum256(content)
	o = NewOllama(network.NewPolicy(network.Settings{Mode: mode}))
	o.host, o.installed = freeHost(t), nil
	o.release = &release{"v1", files.URL + "/ollama.tar.zst", int64(len(content)), hex.EncodeToString(hash[:])}
	t.Cleanup(o.Stop)
	return o, ranges
}

func TestInstallAndRun(t *testing.T) {
	o, ranges := newOllama(t, network.Full)
	is := func(want ai.EngineState) {
		t.Helper()
		if got, err := o.Status(t.Context()); got.State != want || err != nil {
			t.Errorf("%s instead of %s, %v", got.State, want, err)
		}
	}
	is(ai.EngineMissing)
	if o.Start(t.Context()) == nil {
		t.Error("started without being installed")
	}
	var last ai.Progress
	if err := o.Install(t.Context(), func(p ai.Progress) {
		if p.Done < last.Done || p.Total != o.release.size {
			t.Errorf("went from %v to %v", last, p)
		}
		last = p
	}); err != nil {
		t.Fatal(err)
	}
	if last.Done != last.Total || len(*ranges) != 2 || (*ranges)[1] != fmt.Sprintf("bytes=%d-", o.release.size/2) {
		t.Errorf("got %v with %q", last, *ranges)
	}
	dir, _ := ollamaDir()
	if link, err := os.Readlink(filepath.Join(dir, "program", "lib", "ollama", "libx.so")); link != "libx.so.1" || err != nil {
		t.Errorf("got a link to %q, %v", link, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "download-*")); len(left) > 0 {
		t.Errorf("left %v", left)
	}
	is(ai.EngineStopped)
	for range 2 {
		if err := o.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	is(ai.EngineReady)
	o.Stop()
	is(ai.EngineStopped)

	t.Setenv("FAKE_OLLAMA", "broken")
	if err := o.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "no such GPU") {
		t.Errorf("got %v", err)
	}
	if err := o.Erase(); err != nil {
		t.Fatal(err)
	}
	is(ai.EngineMissing)
}

func TestInstallFails(t *testing.T) {
	o, ranges := newOllama(t, network.Offline)
	if err := o.Install(t.Context(), func(ai.Progress) {}); !network.IsBlocked(err) || len(*ranges) > 0 {
		t.Errorf("got %v", err)
	}

	o, _ = newOllama(t, network.Full)
	o.release.sha256 = strings.Repeat("0", 64)
	if err := o.Install(t.Context(), func(ai.Progress) {}); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Errorf("got %v", err)
	}
	if status, _ := o.Status(t.Context()); status.State != ai.EngineMissing {
		t.Errorf("is %s", status.State)
	}

	o, _ = newOllama(t, network.Full)
	ctx, cancel := context.WithCancel(t.Context())
	if err := o.Install(ctx, func(ai.Progress) { cancel() }); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestUnpackStaysInside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.zip")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	files := zip.NewWriter(file)
	entry, _ := files.Create("../outside")
	entry.Write([]byte("x"))
	files.Close()
	file.Close()
	if unpack(t.Context(), path, "a.zip", filepath.Join(dir, "out")) == nil {
		t.Error("unpacked it")
	}
	if _, err := os.Stat(filepath.Join(dir, "outside")); err == nil {
		t.Error("wrote outside of the folder")
	}
}
