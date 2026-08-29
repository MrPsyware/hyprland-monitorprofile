package main

import (
	"reflect"
	"testing"
)

func dell(name, serial string, x int) HyprMonitor {
	return HyprMonitor{
		Name: name, Make: "Dell Inc.", Model: "DELL U2422HE", Serial: serial,
		Description: "Dell Inc. DELL U2422HE " + serial,
		Width:       1920, Height: 1080, RefreshRate: 60, X: x, Y: 0, Scale: 1,
	}
}

// keywordCmds renders a match's monitor configs as legacy keyword args,
// for asserting the fingerprint->port mapping independent of parser mode.
func keywordCmds(m *MatchResult) []string {
	var out []string
	for _, c := range buildMonConfigs(m) {
		out = append(out, c.keyword())
	}
	return out
}

// After an unplug/replug the port names change but fingerprints stay the
// same; the profile must follow the fingerprints to the new names.
func TestMatchSurvivesPortRename(t *testing.T) {
	saved := []HyprMonitor{dell("DP-6", "AAA111", 0), dell("DP-7", "BBB222", 1920)}
	p := snapshotProfile("office", saved)

	replugged := []HyprMonitor{dell("DP-9", "BBB222", 0), dell("DP-10", "AAA111", 0)}
	m := matchProfile(p, replugged)

	if len(m.Pairs) != 2 || len(m.Missing) != 0 || len(m.Extra) != 0 {
		t.Fatalf("pairs=%d missing=%d extra=%d, want 2/0/0", len(m.Pairs), len(m.Missing), len(m.Extra))
	}
	got := keywordCmds(&m)
	want := []string{
		"monitor DP-10,1920x1080@60,0x0,1,transform,0",
		"monitor DP-9,1920x1080@60,1920x0,1,transform,0",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
}

// Two identical monitors (same make/model, e.g. no serial) must both be
// paired, deterministically by port order.
func TestDuplicateFingerprints(t *testing.T) {
	twin := func(name string, x int) HyprMonitor {
		m := dell(name, "", x)
		return m
	}
	p := snapshotProfile("twins", []HyprMonitor{twin("DP-1", 0), twin("DP-2", 1920)})
	m := matchProfile(p, []HyprMonitor{twin("DP-4", 0), twin("DP-3", 0)})
	if len(m.Pairs) != 2 {
		t.Fatalf("pairs = %d, want 2", len(m.Pairs))
	}
	if m.Pairs[0].Monitor.Name != "DP-3" || m.Pairs[1].Monitor.Name != "DP-4" {
		t.Fatalf("pairing order = %s, %s; want DP-3, DP-4", m.Pairs[0].Monitor.Name, m.Pairs[1].Monitor.Name)
	}
}

// A subset of a profile's monitors should still match (partial profile),
// and the full profile should outrank a smaller one when everything is
// plugged in.
func TestBestMatchPartialAndRanking(t *testing.T) {
	laptop := HyprMonitor{Name: "eDP-1", Make: "AUO", Model: "0x4599", Width: 1920, Height: 1080, RefreshRate: 60, Scale: 1}
	a, b := dell("DP-6", "AAA111", 1920), dell("DP-7", "BBB222", 3840)

	store := &Store{Profiles: map[string]*Profile{
		"mobile": snapshotProfile("mobile", []HyprMonitor{laptop}),
		"office": snapshotProfile("office", []HyprMonitor{laptop, a, b}),
	}}

	best, ties, err := bestMatch(store, []HyprMonitor{laptop, a, b})
	if err != nil || best.Profile.Name != "office" || len(ties) != 0 {
		t.Fatalf("full setup: got %v ties=%v err=%v, want office", best, ties, err)
	}

	best, _, err = bestMatch(store, []HyprMonitor{laptop, {Name: "DP-3", Make: "LG", Model: "27UK850", Serial: "X", Width: 3840, Height: 2160, RefreshRate: 60, Scale: 1.5}})
	if err != nil || best.Profile.Name != "mobile" {
		t.Fatalf("laptop+unknown: got %v err=%v, want mobile", best, err)
	}

	// Partial office: laptop + one Dell still ranks office over mobile
	// (2 pairs beats 1).
	best, _, err = bestMatch(store, []HyprMonitor{laptop, a})
	if err != nil || best.Profile.Name != "office" {
		t.Fatalf("partial office: got %v err=%v, want office", best, err)
	}
}

func TestMirrorAndDisable(t *testing.T) {
	a, b := dell("DP-1", "AAA111", 0), dell("DP-2", "BBB222", 0)
	b.MirrorOf = "DP-1"
	c := dell("DP-3", "CCC333", 0)
	c.Disabled = true
	p := snapshotProfile("present", []HyprMonitor{a, b, c})

	// Replug with shuffled names.
	a2, b2, c2 := dell("DP-5", "AAA111", 0), dell("DP-4", "BBB222", 0), dell("DP-6", "CCC333", 0)
	m := matchProfile(p, []HyprMonitor{a2, b2, c2})
	got := keywordCmds(&m)
	want := []string{
		"monitor DP-5,1920x1080@60,0x0,1,transform,0",
		"monitor DP-4,1920x1080@60,0x0,1,mirror,DP-5",
		"monitor DP-6,disable",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
}
