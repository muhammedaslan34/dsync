package controlbar

/*
#cgo pkg-config: gtk+-3.0
#include <stdlib.h>
#include "bar_linux.h"
*/
import "C"

import (
	"bufio"
	"encoding/json"
	"os"
	"runtime"
	"unsafe"

	"dsync/internal/control"
)

// The bar is an X11 window even on Wayland (through XWayland): Wayland has
// no way to float above another program's fullscreen window on GNOME, while
// an X11 override-redirect window is always kept on top.
var childEnv = []string{"GDK_BACKEND=x11"}

// Available reports whether this computer can show the bar.
func Available() bool { return os.Getenv("DISPLAY") != "" }

// Main runs the bar process: it reads a Config and then Updates from
// standard input, a JSON object per line, and prints the actions chosen.
func Main() int {
	runtime.LockOSThread() // GTK stays on one thread
	in := bufio.NewReader(os.Stdin)
	line, err := in.ReadBytes('\n')
	if err != nil {
		return 1
	}
	var cfg Config
	if json.Unmarshal(line, &cfg) != nil || C.bar_init(cbool(cfg.RTL)) == 0 {
		return 1
	}

	full, fullIcon := cfg.Labels.Fullscreen, "view-fullscreen-symbolic"
	if cfg.Fullscreen {
		full, fullIcon = cfg.Labels.Window, "view-restore-symbolic"
	}
	for i := range int(C.bar_monitors()) {
		b := with(cfg.Title, func(title *C.char) *C.Bar { return C.bar_new(C.int(i), title, cbool(cfg.Fullscreen)) })
		for _, s := range cfg.Screens {
			button(b, control.BarScreen+s.ID, "video-display-symbolic", s.Label, s.Current)
		}
		clip := cfg.Labels.ClipboardOff
		if cfg.Clipboard {
			clip = cfg.Labels.ClipboardOn
		}
		button(b, control.BarClipboard, "edit-paste-symbolic", clip, cfg.Clipboard)
		button(b, control.BarFullscreen, fullIcon, full, false)
		button(b, control.BarStop, "window-close-symbolic", cfg.Labels.Stop, false)
		C.bar_show(b)
	}

	go func() {
		for {
			line, err := in.ReadBytes('\n')
			if err != nil {
				C.bar_post_quit() // dsync closed the bar, or is gone
				return
			}
			var u Update
			if json.Unmarshal(line, &u) != nil {
				continue
			}
			tip := cfg.Labels.ClipboardOff
			if u.Clipboard {
				tip = cfg.Labels.ClipboardOn
			}
			// The C side frees both strings.
			C.bar_post_update(cbool(u.Clipboard), C.CString(tip), C.CString(u.Status))
		}
	}()
	C.gtk_main()
	return 0
}

func button(b *C.Bar, action, icon, tip string, on bool) {
	a, i, t := C.CString(action), C.CString(icon), C.CString(tip)
	defer C.free(unsafe.Pointer(a))
	defer C.free(unsafe.Pointer(i))
	defer C.free(unsafe.Pointer(t))
	C.bar_button(b, a, i, t, cbool(on))
}

func with[T any](s string, f func(*C.char) T) T {
	c := C.CString(s)
	defer C.free(unsafe.Pointer(c))
	return f(c)
}

func cbool(b bool) C.int {
	if b {
		return 1
	}
	return 0
}
