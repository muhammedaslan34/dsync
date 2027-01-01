package main

import (
	"fmt"

	"dsync/internal/controlbar"
	"dsync/internal/node"
)

// controlBar connects the node's control session to the bar on the screen,
// in the user's language.
type controlBar struct {
	bar  *controlbar.Bar
	app  *App
	peer string
}

func (a *App) openControlBar(info node.ControlBarInfo, onAction func(string)) node.ControlBar {
	cfg := controlbar.Config{
		Title: info.PeerName, RTL: a.language() == "ar",
		Fullscreen: info.Fullscreen, Clipboard: info.Clipboard,
		Labels: controlbar.Labels{
			ClipboardOn:  a.tr("bar.clipOn", info.PeerName),
			ClipboardOff: a.tr("bar.clipOff", info.PeerName),
			Fullscreen:   a.tr("bar.fullscreen"),
			Window:       a.tr("bar.window"),
			Stop:         a.tr("bar.stop"),
		},
	}
	for _, d := range info.Displays {
		label := d.Name
		if d.Width > 0 && d.Height > 0 {
			label = fmt.Sprintf("%s (%d×%d)", d.Name, d.Width, d.Height)
		}
		cfg.Screens = append(cfg.Screens, controlbar.Screen{ID: d.ID, Label: label, Current: d.ID == info.Screen})
	}
	bar, err := controlbar.Start(cfg, onAction)
	if err != nil {
		return nil // controlling works without it
	}
	return &controlBar{bar: bar, app: a, peer: info.PeerName}
}

func (b *controlBar) Update(clipboard bool, message string) {
	u := controlbar.Update{Clipboard: clipboard}
	if message != "" {
		u.Status = b.app.tr("bar."+message, b.peer)
	}
	b.bar.Update(u)
}

func (b *controlBar) Close() { b.bar.Close() }

// runControlBar reports whether args ask for the control bar process.
func runControlBar(args []string) bool { return len(args) > 1 && args[1] == controlbar.Arg }
