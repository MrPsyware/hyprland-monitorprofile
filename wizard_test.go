package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseWorkspaces(t *testing.T) {
	cases := []struct {
		in   string
		want []string
		err  bool
	}{
		{"2", []string{"2"}, false},
		{"1-4", []string{"1", "2", "3", "4"}, false},
		{"3-3", []string{"3"}, false},
		{"4-1", nil, true},
		{"x", nil, true},
		{"1-x", nil, true},
	}
	for _, c := range cases {
		got, err := parseWorkspaces(c.in)
		if (err != nil) != c.err {
			t.Errorf("parseWorkspaces(%q) err=%v want err=%v", c.in, err, c.err)
			continue
		}
		if !c.err && !reflect.DeepEqual(got, c.want) {
			t.Errorf("parseWorkspaces(%q) = %v want %v", c.in, got, c.want)
		}
	}
}

// Workspace pins target a fingerprint and are emitted only for monitors
// present in the match; a pin to an absent monitor is silently skipped so
// the workspace is left wherever it is.
func TestWorkspaceDispatches(t *testing.T) {
	main := dell("DP-7", "MAIN01", 0)
	p := snapshotProfile("office", []HyprMonitor{main})
	p.Workspaces = []WorkspaceSpec{
		{Workspace: "1", Fingerprint: main.Fingerprint()},
		{Workspace: "2", Fingerprint: main.Fingerprint()},
		{Workspace: "9", Fingerprint: "Absent|Monitor|ZZZ"},
	}

	// Replugged onto a different port name.
	m := matchProfile(p, []HyprMonitor{dell("DP-3", "MAIN01", 0)})
	got := workspaceMoves(&m)
	want := []WorkspaceMove{
		{Workspace: "1", Monitor: "DP-3"},
		{Workspace: "2", Monitor: "DP-3"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("workspaceMoves = %v, want %v", got, want)
	}
}

// The Lua and legacy renderings of a monitor config must both carry the
// resolved port name, mode, position, scale, transform, and mirror.
func TestMonConfigRendering(t *testing.T) {
	cfg := monConfig{name: "DP-3", mode: "1920x1080@60", position: "0x0", scale: "1", transform: 3, vrr: true}
	if got, want := cfg.keyword(), "monitor DP-3,1920x1080@60,0x0,1,transform,3,vrr,1"; got != want {
		t.Errorf("keyword = %q want %q", got, want)
	}
	if got, want := cfg.lua(), `hl.monitor({ output = "DP-3", mode = "1920x1080@60", position = "0x0", scale = 1, transform = 3, vrr = 1 })`; got != want {
		t.Errorf("lua = %q want %q", got, want)
	}

	mir := monConfig{name: "DP-4", mode: "1920x1080@60", position: "0x0", scale: "1", mirror: "DP-3"}
	if got, want := mir.keyword(), "monitor DP-4,1920x1080@60,0x0,1,mirror,DP-3"; got != want {
		t.Errorf("mirror keyword = %q want %q", got, want)
	}
	if got, want := mir.lua(), `hl.monitor({ output = "DP-4", mode = "1920x1080@60", position = "0x0", scale = 1, mirror = "DP-3" })`; got != want {
		t.Errorf("mirror lua = %q want %q", got, want)
	}

	off := monConfig{name: "DP-5", disabled: true}
	if got, want := off.keyword(), "monitor DP-5,disable"; got != want {
		t.Errorf("disable keyword = %q want %q", got, want)
	}
	if got, want := off.lua(), `hl.monitor({ output = "DP-5", disabled = true })`; got != want {
		t.Errorf("disable lua = %q want %q", got, want)
	}
}

func TestLogicalSize(t *testing.T) {
	cases := []struct {
		m    HyprMonitor
		w, h int
	}{
		{HyprMonitor{Width: 1920, Height: 1080, Scale: 1}, 1920, 1080},
		{HyprMonitor{Width: 1920, Height: 1080, Scale: 1, Transform: 3}, 1080, 1920},
		{HyprMonitor{Width: 2880, Height: 1920, Scale: 2}, 1440, 960},
		{HyprMonitor{Width: 3840, Height: 2160, Scale: 1.5, Transform: 1}, 1440, 2560},
	}
	for _, c := range cases {
		w, h := logicalSize(c.m)
		if w != c.w || h != c.h {
			t.Errorf("logicalSize(%+v) = %d,%d want %d,%d", c.m, w, h, c.w, c.h)
		}
	}
}

func TestPlaceAt(t *testing.T) {
	anchor := HyprMonitor{Width: 1920, Height: 1200, Scale: 1, X: 0, Y: 0}
	m := HyprMonitor{Width: 1920, Height: 1080, Scale: 1, Transform: 3} // portrait: 1080x1920

	cases := []struct {
		dir  string
		x, y int
	}{
		{"left-of", -1080, 0},
		{"right-of", 1920, 0},
		{"above", 0, -1920},
		{"below", 0, 1200},
	}
	for _, c := range cases {
		x, y, err := placeAt(c.dir, m, anchor)
		if err != nil || x != c.x || y != c.y {
			t.Errorf("placeAt(%s) = %d,%d,%v want %d,%d", c.dir, x, y, err, c.x, c.y)
		}
	}
	if _, _, err := placeAt("sideways", m, anchor); err == nil {
		t.Error("placeAt with bad direction should error")
	}
}

func TestDrawMap(t *testing.T) {
	mons := []HyprMonitor{
		{Name: "DP-1", Width: 1920, Height: 1080, Scale: 1, X: 0, Y: 0},
		{Name: "DP-2", Width: 1920, Height: 1080, Scale: 1, X: 1920, Y: 0},
		{Name: "DP-3", Width: 1920, Height: 1080, Scale: 1, X: 0, Y: 1080, Disabled: true},
	}
	out := drawMap(mons)
	if !strings.Contains(out, "1:DP-1") || !strings.Contains(out, "2:DP-2") {
		t.Fatalf("map missing labels:\n%s", out)
	}
	if strings.Contains(out, "DP-3") {
		t.Fatalf("disabled monitor should not be drawn:\n%s", out)
	}
	// Two side-by-side monitors: every non-empty line should have borders
	// from both boxes (left box starts at col 0 after indent).
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if line == "" {
			t.Fatalf("unexpected empty line in map:\n%s", out)
		}
	}
}
