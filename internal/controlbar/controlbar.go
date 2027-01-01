// Package controlbar is the small toolbar at the top of the screen while
// another computer is being controlled. It stays tucked away as a thin
// handle and opens when the pointer touches it.
//
// Moonlight draws the remote screen in its own window, so the bar has to
// float above another program, usually a fullscreen one. It runs as a
// separate process (this same program started with Arg): it needs its own
// connection to the display, and a problem in it can't take dsync down.
package controlbar

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
)

// Arg starts the program as the bar instead of the app.
const Arg = "--control-bar"

// Screen is one of the controlled computer's screens.
type Screen struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Current bool   `json:"current"`
}

// Labels are the bar's texts, in the user's language.
type Labels struct {
	ClipboardOn  string `json:"clipboardOn"`
	ClipboardOff string `json:"clipboardOff"`
	Fullscreen   string `json:"fullscreen"`
	Window       string `json:"window"`
	Stop         string `json:"stop"`
}

// Config is what the bar shows.
type Config struct {
	Title      string   `json:"title"`
	RTL        bool     `json:"rtl"`
	Fullscreen bool     `json:"fullscreen"`
	Clipboard  bool     `json:"clipboard"`
	Screens    []Screen `json:"screens"`
	Labels     Labels   `json:"labels"`
}

// Update changes a bar that is showing.
type Update struct {
	Clipboard bool   `json:"clipboard"`
	Status    string `json:"status"` // shown briefly
}

// Bar is a running toolbar.
type Bar struct {
	mu sync.Mutex
	in io.WriteCloser
}

// Start shows the bar. onAction is called, one at a time, with the
// control.Bar… action of each button pressed.
func Start(cfg Config, onAction func(string)) (*Bar, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, Arg)
	cmd.Env = append(os.Environ(), childEnv...)
	return start(cmd, cfg, onAction)
}

func start(cmd *exec.Cmd, cfg Config, onAction func(string)) (*Bar, error) {
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	b := &Bar{in: in}
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			if a := strings.TrimSpace(sc.Text()); a != "" {
				onAction(a)
			}
		}
		cmd.Wait()
	}()
	if err := b.send(cfg); err != nil {
		b.Close()
		return nil, err
	}
	return b, nil
}

func (b *Bar) send(v any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return json.NewEncoder(b.in).Encode(v)
}

// Update changes what the bar shows.
func (b *Bar) Update(u Update) { b.send(u) }

// Close takes the bar away: it quits when its input ends.
func (b *Bar) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.in.Close()
}
