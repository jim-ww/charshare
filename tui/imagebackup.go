package tui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"os"
	"path/filepath"
	"strings"

	"charshare/core/data"
	"charshare/core/network"
	"charshare/core/store"
)

// imageBackup keeps copies of character images, for when the original ones
// are gone.
type imageBackup struct {
	app         *App
	names       map[string]bool // of the files
	running     bool
	done, total int
}

func imageBackupDir() (string, error) {
	dir, err := store.DefaultDir()
	return filepath.Join(dir, "images"), err
}

func imageBackupName(address string) string {
	sum := sha256.Sum256([]byte(address))
	return hex.EncodeToString(sum[:])
}

func readImageBackup(address string) ([]byte, error) {
	dir, err := imageBackupDir()
	if err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(dir, imageBackupName(address)))
}

func writeImageBackup(address string, content []byte) error {
	dir, err := imageBackupDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, imageBackupName(address))
	if err := os.WriteFile(path+".tmp", content, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func (b *imageBackup) list() {
	if b.running {
		return
	}
	fetched(b.app, func(context.Context) (map[string]bool, error) {
		dir, err := imageBackupDir()
		if err != nil {
			return nil, err
		}
		entries, err := os.ReadDir(dir)
		if os.IsNotExist(err) {
			err = nil
		}
		names := map[string]bool{}
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".tmp") {
				names[entry.Name()] = true
			}
		}
		return names, err
	}, func(names map[string]bool, err error) {
		if err != nil {
			b.app.notifyError(err)
		} else if !b.running {
			b.names = names
		}
	})
}

// missing returns the images of the user's own and saved characters that have
// no copy, and how many images there are.
func (b *imageBackup) missing() (addresses []string, total int) {
	known := map[string]bool{}
	add := func(c *data.Character) {
		if c == nil {
			return
		}
		for _, item := range c.Media {
			if item.Type == "video" || item.URL == "" || known[item.URL] || strings.HasPrefix(item.URL, "data:") {
				continue
			}
			known[item.URL] = true
			if !b.names[imageBackupName(item.URL)] {
				addresses = append(addresses, item.URL)
			}
		}
	}
	for _, own := range b.app.own {
		add(own.Character)
	}
	for _, saved := range b.app.saved {
		add(saved.Character)
	}
	return addresses, len(known)
}

// run downloads what is missing. Images that can't be loaded are left out.
func (b *imageBackup) run() {
	a := b.app
	addresses, _ := b.missing()
	b.running, b.done, b.total = true, 0, len(addresses)
	client, running := a.policy.Client(network.Read), a.ctx
	save := func(address string) error {
		ctx, cancel := context.WithTimeout(running, imageTimeout)
		defer cancel()
		content, err := loadBytes(ctx, client, address)
		if err != nil {
			return err
		}
		if _, _, err := image.DecodeConfig(bytes.NewReader(content)); err != nil {
			return err
		}
		return writeImageBackup(address, content)
	}
	go func() {
		for _, address := range addresses {
			err := save(address)
			if running.Err() != nil {
				return
			}
			a.Do(func() {
				b.done++
				if err == nil {
					b.names[imageBackupName(address)] = true
				}
			})
		}
		a.Do(func() { b.running = false })
	}()
}

func (b *imageBackup) clear(done func()) {
	fetched(b.app, func(context.Context) (struct{}, error) {
		dir, err := imageBackupDir()
		if err == nil {
			err = os.RemoveAll(dir)
		}
		return struct{}{}, err
	}, func(_ struct{}, err error) {
		if err != nil {
			b.app.notifyError(err)
			return
		}
		b.names = map[string]bool{}
		done()
	})
}
