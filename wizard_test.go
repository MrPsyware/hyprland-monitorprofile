package main

import (
	"strings"
	"testing"
)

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
