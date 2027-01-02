package native

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"

	"charshare/core/ai"
	"charshare/core/network"
)

// release is a version of Ollama to download.
type release struct {
	version string
	url     string
	size    int64
	sha256  string
}

const (
	ollamaVersion = "v0.40.26"
	attempts      = 5                // without any progress
	stalled       = 60 * time.Second // is how long nothing may arrive
)

// ollamaRelease returns nil if none runs here. The hashes are the ones that
// GitHub lists for the release.
func ollamaRelease() *release {
	file := map[string]release{
		"linux/amd64":   {url: "ollama-linux-amd64.tar.zst", size: 1757318934, sha256: "af4d3fd9162092b20626fcf1c28903d45fffe4b32a58a10343121467122a802d"},
		"linux/arm64":   {url: "ollama-linux-arm64.tar.zst", size: 1822722683, sha256: "9be76f2e6c315b9d60b4a4bdcf6620e91bb742ab238f0daffb71a4c8e110aaaa"},
		"darwin/amd64":  {url: "ollama-darwin.tgz", size: 199141603, sha256: "9398294c675959cbe0e01aa87682dc01efd36a38d307eaa7ce1ba4bae040ab3c"},
		"darwin/arm64":  {url: "ollama-darwin.tgz", size: 199141603, sha256: "9398294c675959cbe0e01aa87682dc01efd36a38d307eaa7ce1ba4bae040ab3c"},
		"windows/amd64": {url: "ollama-windows-amd64.zip", size: 1812044673, sha256: "29af00634c3e9122d0c48bc4973b96b5a1fd62ce359b0a25043c36c522bfc891"},
		"windows/arm64": {url: "ollama-windows-arm64.zip", size: 467698014, sha256: "fe1fd4d173883f2f4cc2dee2b33df05412afdc7ca4635690a3048aaa67687984"},
	}
	r, ok := file[runtime.GOOS+"/"+runtime.GOARCH]
	if _, err := os.Stat("/etc/NIXOS"); !ok || err == nil { // which can't run it
		return nil
	}
	r.version = ollamaVersion
	r.url = "https://github.com/ollama/ollama/releases/download/" + ollamaVersion + "/" + r.url
	return &r
}

// download gets the file, or what is missing of it.
func (r *release) download(ctx context.Context, client *http.Client, to string, emit func(ai.Progress)) error {
	file, err := os.OpenFile(to, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	done, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	for failures := 0; done < r.size; {
		emit(ai.Progress{Done: done, Total: r.size})
		before := done
		done, err = r.continueAt(ctx, client, file, done, emit)
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if err == nil {
			continue
		}
		var local *fs.PathError
		if failures++; done > before {
			failures = 0
		}
		if failures >= attempts || errors.As(err, &local) || errors.Is(err, errRefused) || network.IsBlocked(err) {
			return fmt.Errorf("couldn't download Ollama: %w", err)
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(time.Second << failures):
		}
	}
	emit(ai.Progress{Done: r.size, Total: r.size})
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != r.sha256 {
		file.Close()
		os.Remove(to)
		return errors.New("the download of Ollama is damaged, try again")
	}
	return nil
}

// errRefused is for answers that trying again won't change.
var errRefused = errors.New("the server refused")

func (r *release) continueAt(ctx context.Context, client *http.Client, file *os.File, done int64, emit func(ai.Progress)) (int64, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	watchdog := time.AfterFunc(stalled, cancel)
	defer watchdog.Stop()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url, nil)
	if err != nil {
		return done, err
	}
	if done > 0 {
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-", done))
	}
	response, err := client.Do(request)
	if err != nil {
		return done, err
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusOK:
		done = 0 // it can't continue
	case response.StatusCode == http.StatusPartialContent && done > 0:
	case response.StatusCode >= 500, response.StatusCode == http.StatusTooManyRequests:
		return done, errors.New(response.Status)
	default:
		return done, fmt.Errorf("%w: %s", errRefused, response.Status)
	}
	if _, err := file.Seek(done, io.SeekStart); err != nil {
		return done, err
	}
	if err := file.Truncate(done); err != nil {
		return done, err
	}
	buffer := make([]byte, 256<<10)
	for done < r.size {
		n, readErr := response.Body.Read(buffer[:min(int64(len(buffer)), r.size-done)])
		if n > 0 {
			watchdog.Reset(stalled)
			if _, err := file.Write(buffer[:n]); err != nil {
				return done, err
			}
			done += int64(n)
			emit(ai.Progress{Done: done, Total: r.size})
		}
		if readErr != nil && done < r.size {
			return done, readErr
		}
	}
	return done, nil
}

// unpack puts the content of an archive into a new folder. The name tells what
// kind of archive it is.
func unpack(ctx context.Context, archive, name, dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	// Nothing gets out of it, whatever the archive says.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if strings.HasSuffix(name, ".zip") {
		return unzip(ctx, archive, root)
	}
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	var content io.Reader
	if strings.HasSuffix(name, ".zst") {
		decoder, err := zstd.NewReader(file)
		if err != nil {
			return err
		}
		defer decoder.Close()
		content = decoder
	} else if content, err = gzip.NewReader(file); err != nil {
		return err
	}
	return untar(ctx, content, root)
}

func untar(ctx context.Context, content io.Reader, root *os.Root) error {
	entries := tar.NewReader(content)
	for {
		entry, err := entries.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		name := path.Clean(entry.Name)
		switch entry.Typeflag {
		case tar.TypeReg:
			err = place(root, name, entry.FileInfo().Mode(), entries)
		case tar.TypeSymlink:
			if err = root.MkdirAll(path.Dir(name), 0o700); err == nil {
				err = root.Symlink(entry.Linkname, name)
			}
		case tar.TypeLink:
			if err = root.MkdirAll(path.Dir(name), 0o700); err == nil {
				err = root.Link(path.Clean(entry.Linkname), name)
			}
		}
		if err != nil {
			return err
		}
	}
}

func unzip(ctx context.Context, archive string, root *os.Root) error {
	entries, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer entries.Close()
	for _, entry := range entries.File {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if !entry.Mode().IsRegular() {
			continue
		}
		content, err := entry.Open()
		if err != nil {
			return err
		}
		err = place(root, path.Clean(strings.ReplaceAll(entry.Name, `\`, "/")), entry.Mode(), content)
		content.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func place(root *os.Root, name string, mode fs.FileMode, content io.Reader) error {
	name = filepath.FromSlash(name)
	if err := root.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600|mode.Perm()&0o100)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, content)
	return errors.Join(err, file.Close())
}
