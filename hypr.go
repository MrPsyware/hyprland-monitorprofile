package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// HyprMonitor is the subset of `hyprctl -j monitors all` output we care about.
type HyprMonitor struct {
	ID          int      `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Make        string   `json:"make"`
	Model       string   `json:"model"`
	Serial      string   `json:"serial"`
	Width       int      `json:"width"`
	Height      int      `json:"height"`
	RefreshRate float64  `json:"refreshRate"`
	X           int      `json:"x"`
	Y           int      `json:"y"`
	Scale       float64  `json:"scale"`
	Transform   int      `json:"transform"`
	VRR         bool     `json:"vrr"`
	Disabled    bool     `json:"disabled"`
	Focused     bool     `json:"focused"`
	MirrorOf    string   `json:"mirrorOf"`
	Modes       []string `json:"availableModes"`
}

// Fingerprint identifies the physical panel independently of the port
// (DP-6 etc.) it happens to be connected to.
func (m HyprMonitor) Fingerprint() string {
	if m.Make == "" && m.Model == "" && m.Serial == "" {
		return m.Description
	}
	return m.Make + "|" + m.Model + "|" + m.Serial
}

func hyprctl(args ...string) (string, error) {
	out, err := exec.Command("hyprctl", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("hyprctl %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func getMonitors() ([]HyprMonitor, error) {
	out, err := hyprctl("-j", "monitors", "all")
	if err != nil {
		return nil, err
	}
	var mons []HyprMonitor
	if err := json.Unmarshal([]byte(out), &mons); err != nil {
		return nil, fmt.Errorf("parsing hyprctl monitors output: %w", err)
	}
	return mons, nil
}

// eventSocket connects to Hyprland's socket2, which streams events like
// "monitoradded>>DP-6".
func eventSocket() (net.Conn, error) {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	sig := os.Getenv("HYPRLAND_INSTANCE_SIGNATURE")
	if runtimeDir == "" || sig == "" {
		return nil, fmt.Errorf("XDG_RUNTIME_DIR or HYPRLAND_INSTANCE_SIGNATURE not set; is Hyprland running?")
	}
	return net.Dial("unix", filepath.Join(runtimeDir, "hypr", sig, ".socket2.sock"))
}

// readEvents sends the event name (part before ">>") of every socket2 line to out.
func readEvents(conn net.Conn, out chan<- string) error {
	scanner := bufio.NewScanner(conn)
	for scanner.Scan() {
		event, _, _ := strings.Cut(scanner.Text(), ">>")
		out <- event
	}
	return scanner.Err()
}
