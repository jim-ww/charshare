//go:build !js

package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// DirEnv overrides the data folder.
const DirEnv = "CHARSHARE_DATA_DIR"

// DefaultDir is the data folder shared by all native charshare apps.
func DefaultDir() (string, error) {
	if dir := os.Getenv(DirEnv); dir != "" {
		return filepath.Abs(dir)
	}
	base, err := userDataDir()
	if err != nil {
		return "", err
	}
	// On Linux the parent also holds the webview's files.
	return filepath.Join(base, "charshare", "data"), nil
}

func userDataDir() (string, error) {
	switch runtime.GOOS {
	case "windows":
		return os.UserCacheDir() // %LocalAppData%, which isn't cleaned up
	case "darwin":
		return os.UserConfigDir() // ~/Library/Application Support
	}
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("can't find a folder for app data: " + err.Error())
	}
	return filepath.Join(home, ".local", "share"), nil
}
