package ui

import (
	"errors"
	"os"
	"os/exec"
	"strings"
)

// editExternally lets the user change a text in the editor of their choice.
func (u *UI) editExternally(text string) (string, error) {
	command := os.Getenv("VISUAL")
	if command == "" {
		command = os.Getenv("EDITOR")
	}
	args := strings.Fields(command)
	if len(args) == 0 {
		return "", errors.New("no editor is set")
	}
	file, err := os.CreateTemp("", "charshare-*.md") // only readable by the user
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	_, err = file.WriteString(text)
	if err := errors.Join(err, file.Close()); err != nil {
		return "", err
	}
	if err := u.screen.Suspend(); err != nil {
		return "", err
	}
	editor := exec.Command(args[0], append(args[1:], file.Name())...)
	editor.Stdin, editor.Stdout, editor.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = editor.Run()
	u.images.shown = nil
	if err := errors.Join(err, u.screen.Resume()); err != nil {
		return "", err
	}
	u.screen.Sync()
	edited, err := os.ReadFile(file.Name())
	if err != nil {
		return "", err
	}
	out := strings.ReplaceAll(string(edited), "\r\n", "\n")
	if !strings.HasSuffix(text, "\n") {
		out = strings.TrimSuffix(out, "\n") // most editors add one
	}
	return out, nil
}
