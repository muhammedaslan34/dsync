package node

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"dsync/internal/client"
	"dsync/internal/clip"
	"dsync/internal/control"
	"dsync/internal/proto"
)

// While Moonlight is open, dsync keeps a session for it: the control bar at
// the top of the screen, and sharing what is copied here with the computer
// being controlled.

// Messages the control bar shows for a moment.
const (
	BarCopied     = "copied"      // the clipboard arrived over there
	BarCopyFailed = "copy-failed" // it didn't
	// BarCopyRefused: the other computer doesn't take it (an older dsync
	// there, with clipboard sync off).
	BarCopyRefused = "copy-refused"
	BarSwitching   = "switching"
)

// ControlBar is the toolbar shown while controlling another computer.
type ControlBar interface {
	// Update shows whether the clipboard is shared, and a Bar… message (or
	// "" for none).
	Update(clipboard bool, message string)
	Close()
}

// ControlBarInfo is what the control bar shows.
type ControlBarInfo struct {
	PeerName   string
	Fullscreen bool
	Clipboard  bool
	Displays   []proto.Display // to choose from; empty if there is no choice
	Screen     string          // the one being shown
}

// OpenControlBar shows the control bar. It calls onAction with each
// control.Bar… chosen, and returns nil if there can't be a bar here.
type OpenControlBar func(info ControlBarInfo, onAction func(string)) ControlBar

// SetControlBar gives the node a way to show the control bar. Call it
// before Run.
func (n *Node) SetControlBar(open OpenControlBar) { n.openControlBar = open }

type controlSession struct {
	peer     Peer
	addr, fp string
	opts     ControlOptions
	screen   string // the screen being shown
	displays []proto.Display
	stream   *control.Stream

	// Protected by Node.mu.
	clipboard bool
	bar       ControlBar
}

// startSession runs until Moonlight quits.
func (n *Node) startSession(ctx context.Context, peer Peer, addr, fp string, opts ControlOptions, st proto.ControlStatus, stream *control.Stream) {
	s := &controlSession{peer: peer, addr: addr, fp: fp, opts: opts, stream: stream, clipboard: opts.Clipboard, screen: currentScreen(st)}
	if st.Configurable && len(st.Displays) > 1 {
		s.displays = st.Displays
	}
	n.mu.Lock()
	n.sessions[peer.ID] = s
	n.mu.Unlock()

	// ctx ends with the setup; the session goes on.
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	if n.openControlBar != nil {
		bar := n.openControlBar(ControlBarInfo{
			PeerName: peer.Name, Fullscreen: opts.DisplayMode != "windowed", Clipboard: opts.Clipboard,
			Displays: s.displays, Screen: s.screen,
		}, func(action string) { n.controlAction(ctx, s, action) })
		n.mu.Lock()
		s.bar = bar
		n.mu.Unlock()
	}
	// Something copied just before connecting can be pasted there too.
	if opts.Clipboard {
		go n.shareClipboardNow(ctx, s)
	}
	go func() {
		<-stream.Done()
		cancel()
		n.mu.Lock()
		if n.sessions[peer.ID] == s {
			delete(n.sessions, peer.ID)
		}
		bar := s.bar
		n.mu.Unlock()
		if bar != nil {
			bar.Close()
		}
	}()
}

// stopSession closes the Moonlight window controlling peerID, if any.
func (n *Node) stopSession(peerID string) {
	n.mu.Lock()
	s := n.sessions[peerID]
	n.mu.Unlock()
	if s != nil {
		s.stream.Stop()
	}
}

// controlAction does what was chosen in the control bar. Moonlight can't be
// told to change screens or its window while it runs, so those open it again.
func (n *Node) controlAction(ctx context.Context, s *controlSession, action string) {
	n.mu.Lock()
	opts := s.opts
	opts.Clipboard = s.clipboard
	n.mu.Unlock()

	id, isScreen := strings.CutPrefix(action, control.BarScreen)
	switch {
	case action == control.BarStop:
		s.stream.Stop()
		return
	case action == control.BarClipboard:
		n.mu.Lock()
		s.clipboard = !s.clipboard
		on := s.clipboard
		n.mu.Unlock()
		n.showOnBar(s, "")
		if on {
			go n.shareClipboardNow(ctx, s)
		}
		return
	case action == control.BarFullscreen:
		if opts.DisplayMode == "windowed" {
			opts.DisplayMode = "fullscreen"
		} else {
			opts.DisplayMode = "windowed"
		}
	case isScreen && id != s.screen:
		var chosen *proto.Display
		for i := range s.displays {
			if s.displays[i].ID == id {
				chosen = &s.displays[i]
			}
		}
		if chosen == nil {
			return
		}
		opts.Screen = id
		if !opts.Zoom {
			opts.Resolution = fullSize(*chosen, opts.LocalSize, opts.Resolution)
		}
	default:
		return
	}
	n.mu.Lock()
	busy := n.controls[s.peer.ID] != nil
	n.mu.Unlock()
	if busy {
		return // already switching
	}
	n.showOnBar(s, BarSwitching)
	if err := n.StartControl(context.WithoutCancel(ctx), s.peer.ID, opts); err != nil {
		n.emit(EventControl, ControlState{PeerID: s.peer.ID, Step: "error", Message: err.Error()})
	}
}

func (n *Node) showOnBar(s *controlSession, message string) {
	n.mu.Lock()
	bar, on := s.bar, s.clipboard
	n.mu.Unlock()
	if bar != nil {
		bar.Update(on, message)
	}
}

// currentScreen is the screen Sunshine shows: the chosen one or the main one.
func currentScreen(st proto.ControlStatus) string {
	if st.Screen != "" {
		return st.Screen
	}
	for _, d := range st.Displays {
		if d.Primary {
			return d.ID
		}
	}
	return ""
}

// fullSize is the stream size for showing d at full size: d's own, or this
// computer's (local) if that is smaller. current is kept if neither is known.
func fullSize(d proto.Display, local, current string) string {
	var w, h int
	fmt.Sscanf(local, "%dx%d", &w, &h)
	switch {
	case d.Width > 0 && d.Height > 0 && (w*h == 0 || d.Width*d.Height < w*h):
		return fmt.Sprintf("%dx%d", d.Width, d.Height)
	case w*h > 0:
		return local
	}
	return current
}

// --- clipboard ---

// clipboardSessions are the sessions that share this clipboard, by peer id.
func (n *Node) clipboardSessions() map[string]*controlSession {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := map[string]*controlSession{}
	for id, s := range n.sessions {
		if s.clipboard {
			out[id] = s
		}
	}
	return out
}

// shareClipboardNow sends what is on the clipboard already.
func (n *Node) shareClipboardNow(ctx context.Context, s *controlSession) {
	n.clip.mu.Lock()
	board := n.clip.board
	n.clip.mu.Unlock()
	if board == nil {
		return
	}
	if c := board.Read(ctx); shareable(c) {
		n.sendToSession(ctx, s, c)
	}
}

func (n *Node) sendToSession(ctx context.Context, s *controlSession, c clip.Content) {
	if t, ok := n.trusted(s.peer.ID); !ok || t.Fingerprint != s.fp {
		return // unpaired meanwhile
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	msg := n.clipboardMessage(c)
	msg.Control = true
	err := n.cl.SendClipboard(ctx, s.addr, s.fp, msg)
	var status *client.StatusError
	switch {
	case err == nil:
		n.showOnBar(s, BarCopied)
	case errors.As(err, &status) && status.Code == http.StatusForbidden:
		n.showOnBar(s, BarCopyRefused)
	default:
		n.showOnBar(s, BarCopyFailed)
	}
}
