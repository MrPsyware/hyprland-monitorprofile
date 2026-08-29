package main

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

// Hyprland 0.56 replaced the legacy config parser with a Lua one. Under the
// Lua parser the old runtime commands no longer work: `hyprctl keyword
// monitor ...` is rejected ("keyword can't work with non-legacy parsers"),
// and `hyprctl dispatch ...` mis-parses its arguments as Lua. The layout
// must instead be driven through `hyprctl eval` against the Lua API:
//
//	hl.monitor({ output=, mode=, position=, scale=, transform=, ... })
//	hl.dispatch(hl.dsp.workspace.move({ workspace=, monitor= }))
//	hl.dispatch(hl.dsp.focus({ monitor= }))
//
// We detect the parser once and keep the legacy path for older Hyprland.

var (
	luaModeOnce   sync.Once
	luaModeResult bool
)

// luaMode reports whether Hyprland uses the Lua config parser (0.56+), in
// which case monitor and dispatch changes must go through `hyprctl eval`.
// Older Hyprland has no `eval` command, so the probe fails and we fall back
// to the legacy keyword/dispatch path.
func luaMode() bool {
	luaModeOnce.Do(func() {
		out, err := exec.Command("hyprctl", "eval", "return 1").CombinedOutput()
		luaModeResult = err == nil && strings.TrimSpace(string(out)) == "ok"
	})
	return luaModeResult
}

// monConfig is a monitor configuration to apply, renderable either as a
// legacy `monitor` keyword argument or as a Lua hl.monitor() call.
type monConfig struct {
	name      string
	mode      string // "1920x1080@60", "preferred", "highres"
	position  string // "0x0", "auto"
	scale     string // numeric text, e.g. "1" or "1.25"
	transform int
	vrr       bool
	mirror    string // port name to mirror, or ""
	disabled  bool
}

// monConfigFromSpec builds the config for a saved monitor spec on a given
// port. fpToName resolves a mirror target's fingerprint to its port name.
func monConfigFromSpec(name string, spec MonitorSpec, fpToName map[string]string) monConfig {
	c := monConfig{name: name, disabled: spec.Disabled}
	if spec.Disabled {
		return c
	}
	c.mode = fmt.Sprintf("%dx%d@%s", spec.Width, spec.Height, formatFloat(spec.RefreshRate))
	c.position = fmt.Sprintf("%dx%d", spec.X, spec.Y)
	c.scale = formatFloat(spec.Scale)
	c.transform = spec.Transform
	c.vrr = spec.VRR
	if spec.MirrorOf != "" {
		if target, ok := fpToName[spec.MirrorOf]; ok {
			c.mirror = target
		}
	}
	return c
}

func (c monConfig) keyword() string {
	if c.disabled {
		return "monitor " + c.name + ",disable"
	}
	kw := fmt.Sprintf("monitor %s,%s,%s,%s", c.name, c.mode, c.position, c.scale)
	if c.mirror != "" {
		return kw + ",mirror," + c.mirror
	}
	kw += ",transform," + strconv.Itoa(c.transform)
	if c.vrr {
		kw += ",vrr,1"
	}
	return kw
}

func (c monConfig) lua() string {
	if c.disabled {
		return fmt.Sprintf("hl.monitor({ output = %q, disabled = true })", c.name)
	}
	s := fmt.Sprintf("hl.monitor({ output = %q, mode = %q, position = %q, scale = %s",
		c.name, c.mode, c.position, c.scale)
	if c.mirror != "" {
		s += fmt.Sprintf(", mirror = %q", c.mirror)
	} else {
		s += fmt.Sprintf(", transform = %d", c.transform)
		if c.vrr {
			s += ", vrr = 1"
		}
	}
	return s + " })"
}

// applyMonitors applies a set of monitor configs via the Lua or legacy
// mechanism. With dryRun it prints the hyprctl commands instead of running
// them.
func applyMonitors(cfgs []monConfig, dryRun bool) error {
	if len(cfgs) == 0 {
		return nil
	}
	if luaMode() {
		var parts []string
		for _, c := range cfgs {
			parts = append(parts, c.lua())
		}
		code := strings.Join(parts, "\n")
		if dryRun {
			fmt.Printf("hyprctl eval '%s'\n", code)
			return nil
		}
		_, err := hyprctl("eval", code)
		return err
	}
	if dryRun {
		for _, c := range cfgs {
			fmt.Println("hyprctl keyword", c.keyword())
		}
		return nil
	}
	var batch []string
	for _, c := range cfgs {
		batch = append(batch, "keyword "+c.keyword())
	}
	_, err := hyprctl("--batch", joinBatch(batch))
	return err
}

// WorkspaceMove is a single workspace->monitor relocation.
type WorkspaceMove struct {
	Workspace string
	Monitor   string // port name
}

func luaWorkspaceKey(ws string) string {
	if _, err := strconv.Atoi(ws); err == nil {
		return ws // numeric literal
	}
	return fmt.Sprintf("%q", ws)
}

// applyWorkspaceMoves relocates workspaces to monitors. It is best effort: a
// workspace that does not currently exist is skipped by Hyprland with a
// harmless warning rather than a fatal error.
func applyWorkspaceMoves(moves []WorkspaceMove, dryRun bool) error {
	if len(moves) == 0 {
		return nil
	}
	if luaMode() {
		var parts []string
		for _, mv := range moves {
			parts = append(parts, fmt.Sprintf(
				"hl.dispatch(hl.dsp.workspace.move({ workspace = %s, monitor = %q }))",
				luaWorkspaceKey(mv.Workspace), mv.Monitor))
		}
		code := strings.Join(parts, "\n")
		if dryRun {
			fmt.Printf("hyprctl eval '%s'\n", code)
			return nil
		}
		_, err := hyprctl("eval", code)
		return err
	}
	if dryRun {
		for _, mv := range moves {
			fmt.Printf("hyprctl dispatch moveworkspacetomonitor %s %s\n", mv.Workspace, mv.Monitor)
		}
		return nil
	}
	var batch []string
	for _, mv := range moves {
		batch = append(batch, "dispatch moveworkspacetomonitor "+mv.Workspace+" "+mv.Monitor)
	}
	_, err := hyprctl("--batch", joinBatch(batch))
	return err
}

// focusMonitor focuses a monitor by port name (used by the wizard's
// identify command).
func focusMonitor(name string) error {
	if luaMode() {
		_, err := hyprctl("eval", fmt.Sprintf("hl.dispatch(hl.dsp.focus({ monitor = %q }))", name))
		return err
	}
	_, err := hyprctl("dispatch", "focusmonitor", name)
	return err
}
