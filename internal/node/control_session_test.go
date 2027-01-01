package node

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"dsync/internal/client"
	"dsync/internal/clip"
	"dsync/internal/control"
	"dsync/internal/proto"
)

type fakeBar struct {
	info   ControlBarInfo
	action func(string)

	mu       sync.Mutex
	on       bool
	messages []string
	closed   bool
}

func (b *fakeBar) Update(clipboard bool, message string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.on = clipboard
	if message != "" {
		b.messages = append(b.messages, message)
	}
}

func (b *fakeBar) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
}

func (b *fakeBar) has(message string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, m := range b.messages {
		if m == message {
			return true
		}
	}
	return false
}

func (b *fakeBar) isClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 1000 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// controlSetup is a laptop ready to control a PC with two screens, with
// clipboard sync off on both. The fake Moonlight stays open until stopped.
func controlSetup(t *testing.T) (a, b testNode, f *controlFakes, ab, bb *fakeBoard, bars chan *fakeBar) {
	t.Helper()
	f = newControlFakes(t, true, true)
	sunshineUp(t)
	script, err := os.ReadFile(filepath.Join(f.dir, "moonlight"))
	if err != nil {
		t.Fatal(err)
	}
	// Its child is what has to end, as with the Flatpak.
	s := strings.Replace(string(script), "esac\n", "  stream) sleep 60; echo ended >> \""+f.dir+"/calls\" ;;\nesac\n", 1)
	os.WriteFile(filepath.Join(f.dir, "moonlight"), []byte(s), 0o755)
	os.WriteFile(filepath.Join(f.dir, "paired"), nil, 0o644)

	log := filepath.Join(f.dir, "sunshine.log")
	os.WriteFile(log, []byte(`Currently available display devices:
[{"device_id":"{one}","friendly_name":"DELL","info":{"resolution":{"width":2560,"height":1440},"primary":true}},
 {"device_id":"{two}","friendly_name":"LG","info":{"resolution":{"width":1280,"height":1024},"primary":false}}]`), 0o644)
	f.config["log_path"] = log

	a, b, _, _ = controlPair(t)
	b.cfg.SunshineWeb = f.web.URL
	if err := b.SetSunshineLogin(t.Context(), "admin", "pw"); err != nil {
		t.Fatal(err)
	}
	ab, bb = newFakeBoard(), newFakeBoard()
	a.SetClipboard(ab, nil)
	b.SetClipboard(bb, nil)
	go a.clipLoop(t.Context())
	go b.clipLoop(t.Context())
	bars = make(chan *fakeBar, 4)
	a.SetControlBar(func(info ControlBarInfo, onAction func(string)) ControlBar {
		bar := &fakeBar{info: info, action: onAction}
		bars <- bar
		return bar
	})
	t.Cleanup(func() { a.stopSession(b.cfg.ID) })
	return a, b, f, ab, bb, bars
}

func nextBar(t *testing.T, bars chan *fakeBar) *fakeBar {
	t.Helper()
	select {
	case b := <-bars:
		return b
	case <-time.After(15 * time.Second):
		t.Fatal("no control bar appeared")
		return nil
	}
}

func TestControlSharesClipboardOnlyWhileControlling(t *testing.T) {
	a, b, _, ab, bb, bars := controlSetup(t)
	ab.current = clip.Content{Kind: clip.Text, Data: []byte("copied before")}

	if err := a.StartControl(t.Context(), b.cfg.ID, ControlOptions{Clipboard: true}); err != nil {
		t.Fatal(err)
	}
	bar := nextBar(t, bars)
	if w := waitWritten(t, bb, 1); string(w[0].Data) != "copied before" {
		t.Fatalf("PC got %q", w[0].Data)
	}
	ab.Copy(clip.Content{Kind: clip.Text, Data: []byte("copied while controlling")})
	if w := waitWritten(t, bb, 2); string(w[1].Data) != "copied while controlling" {
		t.Fatalf("PC got %q", w[1].Data)
	}
	waitFor(t, "the bar to say so", func() bool { return bar.has(BarCopied) })

	ab.Copy(clip.Content{Kind: clip.Text, Data: []byte("hunter2"), Sensitive: true})
	bar.action(control.BarClipboard) // off
	ab.Copy(clip.Content{Kind: clip.Text, Data: []byte("private")})
	time.Sleep(200 * time.Millisecond)
	if w := bb.Written(); len(w) != 2 {
		t.Fatalf("PC got %q", w[2].Data)
	}
	ab.current = clip.Content{Kind: clip.Text, Data: []byte("on again")}
	bar.action(control.BarClipboard)
	waitWritten(t, bb, 3)

	bar.action(control.BarStop)
	waitFor(t, "the bar to close", bar.isClosed)
	ab.Copy(clip.Content{Kind: clip.Text, Data: []byte("after stopping")})
	time.Sleep(200 * time.Millisecond)
	if w := bb.Written(); len(w) != 3 {
		t.Fatalf("PC got %q after stopping", w[3].Data)
	}
}

func TestControlClipboardNeedsControlPermission(t *testing.T) {
	a, b, _, _, bb, _ := controlSetup(t)
	target, _ := a.trusted(b.cfg.ID)
	send := func(d proto.ClipboardData) int {
		err := a.cl.SendClipboard(t.Context(), b.addr, target.Fingerprint, d)
		var status *client.StatusError
		if errors.As(err, &status) {
			return status.Code
		} else if err != nil {
			t.Fatal(err)
		}
		return 0
	}
	if got := send(proto.ClipboardData{Kind: clip.Text, Text: "sync"}); got != http.StatusForbidden {
		t.Errorf("ordinary sync while it is off: %d, want 403", got)
	}
	if err := b.SetControlPermission(a.cfg.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := send(proto.ClipboardData{Kind: clip.Text, Text: "control", Control: true}); got != http.StatusForbidden {
		t.Errorf("without the control permission: %d, want 403", got)
	}
	if w := bb.Written(); len(w) != 0 {
		t.Errorf("clipboard was written: %q", w[0].Data)
	}
}

func TestControlBarSwitchesScreenAndWindow(t *testing.T) {
	a, b, f, _, _, bars := controlSetup(t)
	opts := ControlOptions{DisplayMode: "fullscreen", Resolution: "1920x1080", LocalSize: "1920x1080"}
	if err := a.StartControl(t.Context(), b.cfg.ID, opts); err != nil {
		t.Fatal(err)
	}
	first := nextBar(t, bars)
	if len(first.info.Displays) != 2 || first.info.Screen != "{one}" || !first.info.Fullscreen {
		t.Fatalf("bar shows %+v", first.info)
	}
	f.waitCall(t, "--resolution 1920x1080")

	idle := func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.controls[b.cfg.ID] == nil
	}
	waitFor(t, "setup to finish", idle)
	first.action(control.BarScreen + "{one}") // already there
	first.action(control.BarScreen + "{unknown}")
	first.action(control.BarScreen + "{two}")
	second := nextBar(t, bars)
	waitFor(t, "the first bar to close", first.isClosed)
	if second.info.Screen != "{two}" {
		t.Errorf("second bar shows %q", second.info.Screen)
	}
	f.waitCall(t, "--resolution 1280x1024")
	f.mu.Lock()
	if f.config["output_name"] != "{two}" || f.restarts != 1 {
		t.Errorf("Sunshine: %v, %d restarts", f.config["output_name"], f.restarts)
	}
	f.mu.Unlock()

	waitFor(t, "setup to finish", idle)
	second.action(control.BarFullscreen)
	third := nextBar(t, bars)
	if third.info.Fullscreen || third.info.Screen != "{two}" {
		t.Errorf("third bar shows %+v", third.info)
	}
	f.waitCall(t, "--display-mode windowed")
}

func TestFullSize(t *testing.T) {
	d := proto.Display{Width: 2560, Height: 1440}
	for _, c := range []struct {
		d              proto.Display
		local, current string
		want           string
	}{
		{d, "1920x1080", "x", "1920x1080"},
		{d, "3840x2160", "x", "2560x1440"},
		{d, "", "x", "2560x1440"},
		{proto.Display{}, "1920x1080", "x", "1920x1080"},
		{proto.Display{}, "", "800x600", "800x600"},
	} {
		if got := fullSize(c.d, c.local, c.current); got != c.want {
			t.Errorf("fullSize(%v, %q) = %s, want %s", c.d, c.local, got, c.want)
		}
	}
}
