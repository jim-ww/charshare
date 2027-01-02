package native

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"charshare/core/ai"
	"charshare/core/data"
	"charshare/core/network"
	"charshare/core/store"
)

const (
	ollamaHost = "127.0.0.1:11434"
	startTime  = 30 * time.Second
	stopTime   = 5 * time.Second
	maxLog     = 4 << 10 // of what it says, in errors
)

// Ollama finds, installs and runs the program of that name.
type Ollama struct {
	release *release // nil if there is none for this system
	host    string
	probe   *http.Client
	files   *http.Client // for downloads
	// installed are places to look besides PATH.
	installed []string

	installing sync.Mutex
	mu         sync.Mutex // while it's being started or stopped
	server     *server    // if started here
}

// server is a running process.
type server struct {
	command *exec.Cmd
	ended   chan struct{}
}

func NewOllama(policy *network.Policy) *Ollama {
	return &Ollama{
		release: ollamaRelease(), host: ollamaHost, installed: usualPlaces(),
		probe: policy.Client(network.AI), files: policy.Client(network.Read),
	}
}

// ollamaDir has the copy installed here, and its models.
func ollamaDir() (string, error) {
	dir, err := store.DefaultDir()
	return filepath.Join(dir, "ollama"), err
}

func usualPlaces() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/Applications/Ollama.app/Contents/Resources/ollama", "/opt/homebrew/bin/ollama", "/usr/local/bin/ollama"}
	case "windows":
		return []string{filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Ollama", "ollama.exe")}
	}
	return []string{"/usr/local/bin/ollama", "/usr/bin/ollama"}
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// find returns the program, or "", and whether it's the copy installed here.
func (o *Ollama) find() (path string, own bool) {
	if path, err := exec.LookPath("ollama"); err == nil {
		return path, false
	}
	for _, path := range o.installed {
		if isFile(path) {
			return path, false
		}
	}
	if dir, err := ollamaDir(); err == nil {
		if path := programIn(filepath.Join(dir, "program")); path != "" {
			return path, true
		}
	}
	return "", false
}

// programIn returns where the program is in an unpacked release, or "".
func programIn(dir string) string {
	for _, name := range []string{"bin/ollama", "ollama", "ollama.exe"} {
		if path := filepath.Join(dir, filepath.FromSlash(name)); isFile(path) {
			return path
		}
	}
	return ""
}

func (o *Ollama) answers(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+o.host+"/api/version", nil)
	if err != nil {
		return false
	}
	response, err := o.probe.Do(request)
	if err != nil {
		return false
	}
	response.Body.Close()
	return response.StatusCode == http.StatusOK
}

func (o *Ollama) Status(ctx context.Context) (ai.EngineStatus, error) {
	status := ai.EngineStatus{Provider: data.Ollama, State: ai.EngineUnsupported}
	if dir, err := ollamaDir(); err == nil {
		status.Erasable = programIn(filepath.Join(dir, "program")) != ""
	}
	if o.answers(ctx) {
		status.State = ai.EngineReady
	} else if path, _ := o.find(); path != "" {
		status.State = ai.EngineStopped
	} else if o.release != nil {
		status.State, status.Size = ai.EngineMissing, o.release.size
	}
	return status, nil
}

// Start runs it until Stop is called, unless it's running already.
func (o *Ollama) Start(ctx context.Context) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.answers(ctx) {
		return nil
	}
	path, own := o.find()
	if path == "" {
		return errors.New("Ollama isn't installed")
	}
	o.stop() // one that doesn't answer
	dir, err := ollamaDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	logPath := filepath.Join(dir, "server.log")
	log, err := os.Create(logPath)
	if err != nil {
		return err
	}
	defer log.Close() // the process has its own
	command := exec.Command(path, "serve")
	command.Stdout, command.Stderr = log, log
	command.Env = append(os.Environ(), "OLLAMA_HOST="+o.host)
	if own {
		command.Env = append(command.Env, "OLLAMA_MODELS="+filepath.Join(dir, "models"))
	}
	detach(command)
	if err := command.Start(); err != nil {
		return err
	}
	o.server = &server{command, make(chan struct{})}
	go func(s *server) {
		s.command.Wait()
		close(s.ended)
	}(o.server)
	for deadline := time.Now().Add(startTime); time.Now().Before(deadline); {
		if o.answers(ctx) {
			return nil
		}
		select {
		case <-ctx.Done():
			o.stop()
			return context.Cause(ctx)
		case <-o.server.ended:
			o.server = nil
			said, _ := os.ReadFile(logPath)
			said = said[max(0, len(said)-maxLog):]
			return fmt.Errorf("Ollama stopped right away: %s", bytes.TrimSpace(said))
		case <-time.After(100 * time.Millisecond):
		}
	}
	o.stop()
	return errors.New("Ollama didn't start")
}

// Stop ends it if it was started here.
func (o *Ollama) Stop() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.stop()
}

func (o *Ollama) stop() {
	if o.server == nil {
		return
	}
	s := o.server
	o.server = nil
	terminate(s.command.Process)
	select {
	case <-s.ended:
	case <-time.After(stopTime):
		kill(s.command.Process)
		<-s.ended
	}
}

// Erase deletes the copy installed here, and its models.
func (o *Ollama) Erase() error {
	o.installing.Lock()
	defer o.installing.Unlock()
	o.mu.Lock()
	defer o.mu.Unlock()
	o.stop()
	dir, err := ollamaDir()
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// Install downloads it into the data folder. That continues where an earlier
// attempt has stopped.
func (o *Ollama) Install(ctx context.Context, emit func(ai.Progress)) error {
	o.installing.Lock()
	defer o.installing.Unlock()
	if path, _ := o.find(); path != "" {
		return nil
	}
	if o.release == nil {
		return errors.New("Ollama can't be installed on this system")
	}
	dir, err := ollamaDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	archive := filepath.Join(dir, "download-"+o.release.version)
	if err := o.release.download(ctx, o.files, archive, emit); err != nil {
		return err
	}
	unpacked := filepath.Join(dir, "unpacked")
	if err := os.RemoveAll(unpacked); err != nil {
		return err
	}
	if err := unpack(ctx, archive, o.release.url, unpacked); err != nil {
		os.RemoveAll(unpacked)
		return fmt.Errorf("couldn't unpack Ollama: %w", err)
	}
	program := programIn(unpacked)
	if program == "" {
		os.RemoveAll(unpacked)
		return errors.New("the download doesn't have Ollama in it")
	}
	if err := runs(ctx, program); err != nil {
		os.RemoveAll(unpacked)
		return fmt.Errorf("Ollama doesn't run on this system: %w", err)
	}
	if err := os.Rename(unpacked, filepath.Join(dir, "program")); err != nil {
		return err
	}
	return os.Remove(archive)
}

func runs(ctx context.Context, program string) error {
	ctx, cancel := context.WithTimeout(ctx, startTime)
	defer cancel()
	command := exec.CommandContext(ctx, program, "--version")
	detach(command)
	if said, err := command.CombinedOutput(); err != nil {
		return errors.New(strings.TrimSpace(err.Error() + " " + string(said[:min(len(said), maxLog)])))
	}
	return nil
}

var _ ai.Engine = (*Ollama)(nil)
