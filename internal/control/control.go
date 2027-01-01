// Package control sets up remote control of another computer with the
// Moonlight client and the Sunshine host, which do the actual screen
// streaming and input. dsync finds them, starts Sunshine if needed, pairs
// them once, and launches the stream.
package control

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// SunshinePort is Sunshine's GameStream HTTP port; the web UI is one above.
const (
	SunshinePort    = 47989
	SunshineWebPort = SunshinePort + 1
	// DesktopApp is the Sunshine app that streams the whole desktop.
	DesktopApp = "Desktop"
)

// ErrNotPaired means Moonlight isn't paired with that host yet.
var ErrNotPaired = errors.New("moonlight is not paired with this computer")

// Moonlight is a way to run the Moonlight client.
type Moonlight struct {
	cmd []string // program and leading arguments
}

// lookPath and runtimeOS are variables so tests can fake them.
var (
	lookPath  = exec.LookPath
	runtimeOS = runtime.GOOS
	statFile  = os.Stat
)

// FindMoonlight looks for Moonlight: on the PATH, as a Flatpak, or in the
// usual Windows install folder.
func FindMoonlight() (Moonlight, bool) {
	for _, name := range []string{"moonlight", "moonlight-qt"} {
		if p, err := lookPath(name); err == nil {
			return Moonlight{cmd: []string{p}}, true
		}
	}
	if runtimeOS == "linux" && flatpakInstalled("com.moonlight_stream.Moonlight") {
		return Moonlight{cmd: []string{"flatpak", "run", "com.moonlight_stream.Moonlight"}}, true
	}
	if runtimeOS == "darwin" {
		home, _ := os.UserHomeDir()
		for _, dir := range []string{"/Applications", filepath.Join(home, "Applications")} {
			if p := filepath.Join(dir, "Moonlight.app", "Contents", "MacOS", "Moonlight"); fileExists(p) {
				return Moonlight{cmd: []string{p}}, true
			}
		}
	}
	if runtimeOS == "windows" {
		for _, dir := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")} {
			p := filepath.Join(dir, "Moonlight Game Streaming", "Moonlight.exe")
			if dir != "" && fileExists(p) {
				return Moonlight{cmd: []string{p}}, true
			}
		}
	}
	return Moonlight{}, false
}

func (m Moonlight) command(ctx context.Context, args ...string) *exec.Cmd {
	all := append(append([]string{}, m.cmd[1:]...), args...)
	if ctx == nil {
		return exec.Command(m.cmd[0], all...)
	}
	return exec.CommandContext(ctx, m.cmd[0], all...)
}

// Paired reports whether Moonlight is paired with host, by listing its
// apps, which only works once paired. Call it after checking that host's
// Sunshine is reachable (SunshineReachable): Moonlight on Windows exits
// without saying why, so any other failure is taken as "not paired yet".
func (m Moonlight) Paired(ctx context.Context, host string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := m.command(ctx, "list", host).CombinedOutput()
	if err == nil {
		return true, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if strings.Contains(string(out), "Failed to connect") {
		return false, fmt.Errorf("moonlight could not reach %s; is Sunshine running there?", host)
	}
	return false, nil
}

// SunshineReachable reports whether host's Sunshine accepts connections
// from here, i.e. it runs and its firewall lets Moonlight in. It is a
// variable so tests can fake it.
var SunshineReachable = func(host string) bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, fmt.Sprint(SunshinePort)), 3*time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// SunshineFirewallHint says how to let Moonlight reach Sunshine on a
// computer running os.
func SunshineFirewallHint(os string) string {
	if strings.EqualFold(os, "windows") {
		return "On that PC, allow Sunshine in Windows Firewall (its installer normally does), and make sure the network is set to Private: dsync → Settings → Windows Firewall."
	}
	return "On that computer: dsync → Settings → Remote control → Allow through firewall, or run: sudo ufw allow proto tcp to any port 47984,47989,48010 && sudo ufw allow proto udp to any port 47998:48000,48002,48010"
}

// StartPair starts pairing with host using pin, which must then be entered
// in (or sent to) Sunshine on that computer. Moonlight shows a small window
// while it waits. The caller should Wait on or Kill the returned command.
func (m Moonlight) StartPair(host, pin string) (*exec.Cmd, error) {
	cmd := m.command(nil, "pair", host, "--pin", pin)
	return cmd, cmd.Start()
}

// StreamOptions are how the stream looks. Zero values keep Moonlight's own
// settings.
type StreamOptions struct {
	Resolution  string `json:"resolution"`  // "1920x1080", "" = Moonlight's setting
	FPS         int    `json:"fps"`         // 0 = Moonlight's setting
	DisplayMode string `json:"displayMode"` // fullscreen, windowed, borderless, "" = Moonlight's setting
	Bitrate     int    `json:"bitrate"`     // kbit/s, 0 = Moonlight's setting
	// YUV444 keeps full color detail, which keeps text sharp; needs a
	// recent GPU on both sides.
	YUV444 bool `json:"yuv444"`
	// Mouse is "desktop" (the remote pointer follows this one, at its
	// speed), "game" (captured, raw movement) or "" (Moonlight's setting).
	Mouse string `json:"mouse"`
	// MatchHost asks Sunshine to switch the host's screen to the stream's
	// resolution (needs Moonlight's "optimize game settings").
	MatchHost bool `json:"-"`
}

func (o StreamOptions) args() []string {
	var a []string
	if o.Resolution != "" {
		a = append(a, "--resolution", o.Resolution)
	}
	if o.FPS > 0 {
		a = append(a, "--fps", fmt.Sprint(o.FPS))
	}
	if o.Bitrate > 0 {
		a = append(a, "--bitrate", fmt.Sprint(o.Bitrate))
	}
	switch o.DisplayMode {
	case "fullscreen", "windowed", "borderless":
		a = append(a, "--display-mode", o.DisplayMode)
	}
	if o.YUV444 {
		a = append(a, "--yuv444")
	}
	switch o.Mouse {
	case "desktop":
		a = append(a, "--absolute-mouse")
	case "game":
		a = append(a, "--no-absolute-mouse")
	}
	if o.MatchHost {
		a = append(a, "--game-optimization")
	}
	return a
}

// Bitrate returns the stream bitrate in kbit/s for a resolution and frame
// rate: Moonlight's own default (about 20 Mbit/s for 1080p at 60 fps)
// times the quality's factor. Desktops need more than games for sharp
// text, and a home network has plenty.
func Bitrate(resolution string, fps int, quality string) int {
	var w, h int
	if _, err := fmt.Sscanf(resolution, "%dx%d", &w, &h); err != nil || w <= 0 || h <= 0 {
		w, h = 1920, 1080
	}
	if fps <= 0 {
		fps = 60
	}
	base := float64(w*h) / (1920 * 1080) * float64(fps) / 60 * 20000
	factor := map[string]float64{"standard": 1, "high": 2, "best": 3}[quality]
	if factor == 0 {
		factor = 2
	}
	kbps := int(base * factor)
	return max(5000, min(kbps, 150000))
}

// Stream is a running Moonlight window.
type Stream struct {
	cmd  *exec.Cmd
	done chan struct{}
}

// Done closes when Moonlight quits.
func (s *Stream) Done() <-chan struct{} { return s.done }

// Stop closes Moonlight and waits until it is gone.
func (s *Stream) Stop() { stopProcess(s.cmd, s.done) }

// Stream opens a Moonlight window controlling host's desktop. It returns
// once Moonlight has started.
func (m Moonlight) Stream(host string, o StreamOptions) (*Stream, error) {
	cmd := m.command(nil, append([]string{"stream", host, DesktopApp}, o.args()...)...)
	ownGroup(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	s := &Stream{cmd: cmd, done: make(chan struct{})}
	go func() {
		cmd.Wait()
		close(s.done)
	}()
	return s, nil
}

// Sunshine is the Sunshine host on this computer.
type Sunshine struct {
	path    string   // executable, if found
	service []string // command that starts it as a service, if any
}

// FindSunshine looks for Sunshine on this computer.
func FindSunshine() (Sunshine, bool) {
	var s Sunshine
	if p, err := lookPath("sunshine"); err == nil {
		s.path = p
	}
	switch runtimeOS {
	case "linux":
		if unit := SunshineUnit(); unit != "" {
			// Start it through its service, never as a second copy.
			s.service = []string{"systemctl", "--user", "start", unit}
		} else if s.path == "" && flatpakInstalled("dev.lizardbyte.app.Sunshine") {
			s.path = "flatpak"
			s.service = []string{"flatpak", "run", "dev.lizardbyte.app.Sunshine"}
		}
	case "windows":
		p := filepath.Join(os.Getenv("ProgramFiles"), "Sunshine", "sunshine.exe")
		if s.path == "" && fileExists(p) {
			s.path = p
		}
	}
	return s, s.path != "" || s.service != nil
}

// SunshineCheckAddr is where SunshineRunning looks for Sunshine; tests
// point it elsewhere so a real Sunshine on the machine doesn't interfere.
var SunshineCheckAddr = fmt.Sprintf("127.0.0.1:%d", SunshinePort)

// SunshineRunning reports whether a Sunshine host answers on this computer.
func SunshineRunning() bool {
	c, err := net.DialTimeout("tcp", SunshineCheckAddr, time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// Start starts Sunshine and waits up to 15 seconds for it to answer.
func (s Sunshine) Start() error {
	if SunshineRunning() {
		return nil
	}
	var cmd *exec.Cmd
	switch {
	case s.service != nil:
		cmd = exec.Command(s.service[0], s.service[1:]...)
	case s.path != "":
		cmd = exec.Command(s.path)
		detach(cmd) // keep running if dsync quits
	default:
		return errors.New("sunshine is not installed")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	for range 30 {
		if SunshineRunning() {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("sunshine did not start; open it once by hand to finish its setup")
}

func fileExists(p string) bool {
	st, err := statFile(p)
	return err == nil && !st.IsDir()
}

func flatpakInstalled(id string) bool {
	if _, err := lookPath("flatpak"); err != nil {
		return false
	}
	return exec.Command("flatpak", "info", id).Run() == nil
}

// sunshineUnits are the names Sunshine's user service has had: current
// packages use the app id, older ones "sunshine".
var sunshineUnits = []string{"app-dev.lizardbyte.app.Sunshine.service", "sunshine.service"}

// SunshineUnit is the name of Sunshine's systemd user service, or "".
func SunshineUnit() string {
	for _, u := range sunshineUnits {
		if unitExists(u) {
			return u
		}
	}
	return ""
}

func unitExists(unit string) bool {
	if _, err := lookPath("systemctl"); err != nil {
		return false
	}
	out, _ := exec.Command("systemctl", "--user", "list-unit-files", unit).Output()
	return strings.Contains(string(out), unit)
}

// InstallHint says how to install the missing program on this OS.
func InstallHint(program string) string {
	switch program + "/" + runtimeOS {
	case "moonlight/linux":
		return "Install Moonlight: sudo pacman -S moonlight-qt (Arch), or flatpak install flathub com.moonlight_stream.Moonlight"
	case "moonlight/windows":
		return "Install Moonlight: winget install MoonlightGameStreamingProject.Moonlight, or download it from moonlight-stream.org"
	case "sunshine/linux":
		return "Install Sunshine: sudo pacman -S sunshine (Arch), or flatpak install flathub dev.lizardbyte.app.Sunshine, then open it once to set a username and password"
	case "moonlight/darwin":
		return "Install Moonlight: brew install --cask moonlight, or download it from moonlight-stream.org"
	case "sunshine/darwin":
		return "Sunshine's macOS support is experimental; see app.lizardbyte.dev"
	case "sunshine/windows":
		return "Install Sunshine: winget install LizardByte.Sunshine, or download it from app.lizardbyte.dev, then open https://localhost:47990 once to set a username and password"
	}
	return "Install " + program
}
