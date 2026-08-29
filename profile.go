package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"
)

// MonitorSpec is the saved configuration for one physical monitor within a
// profile. Monitors are referenced by fingerprint, never by port name.
type MonitorSpec struct {
	Fingerprint string  `json:"fingerprint"`
	Description string  `json:"description"`
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	RefreshRate float64 `json:"refreshRate"`
	X           int     `json:"x"`
	Y           int     `json:"y"`
	Scale       float64 `json:"scale"`
	Transform   int     `json:"transform"`
	VRR         bool    `json:"vrr"`
	Disabled    bool    `json:"disabled"`
	// MirrorOf holds the fingerprint of the mirrored monitor, or "".
	MirrorOf string `json:"mirrorOf,omitempty"`
}

// WorkspaceSpec pins a workspace to a monitor (by fingerprint) when the
// profile is applied. This is a one-shot move at apply time, not a
// persistent Hyprland binding, so a workspace moved by hand afterwards
// stays put until the next apply.
type WorkspaceSpec struct {
	Workspace   string `json:"workspace"`
	Fingerprint string `json:"fingerprint"`
	Description string `json:"description,omitempty"`
}

type Profile struct {
	Name       string          `json:"name"`
	Monitors   []MonitorSpec   `json:"monitors"`
	Workspaces []WorkspaceSpec `json:"workspaces,omitempty"`
	UpdatedAt  time.Time       `json:"updatedAt"`
}

type Store struct {
	Profiles map[string]*Profile `json:"profiles"`
}

func storePath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "monitorprofile", "profiles.json"), nil
}

func loadStore() (*Store, error) {
	path, err := storePath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return &Store{Profiles: map[string]*Profile{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var s Store
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if s.Profiles == nil {
		s.Profiles = map[string]*Profile{}
	}
	return &s, nil
}

func (s *Store) save() error {
	path, err := storePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// specFromMonitor converts live monitor state into a saved spec.
// nameToFP maps port names to fingerprints, for mirror targets.
func specFromMonitor(m HyprMonitor, nameToFP map[string]string) MonitorSpec {
	spec := MonitorSpec{
		Fingerprint: m.Fingerprint(),
		Description: m.Description,
		Width:       m.Width,
		Height:      m.Height,
		RefreshRate: m.RefreshRate,
		X:           m.X,
		Y:           m.Y,
		Scale:       m.Scale,
		Transform:   m.Transform,
		VRR:         m.VRR,
		Disabled:    m.Disabled,
	}
	if m.MirrorOf != "" && m.MirrorOf != "none" {
		spec.MirrorOf = nameToFP[m.MirrorOf]
	}
	return spec
}

func nameToFPMap(mons []HyprMonitor) map[string]string {
	out := map[string]string{}
	for _, m := range mons {
		out[m.Name] = m.Fingerprint()
	}
	return out
}

// snapshotProfile captures the current monitor layout as a profile.
func snapshotProfile(name string, mons []HyprMonitor) *Profile {
	nameToFP := nameToFPMap(mons)
	p := &Profile{Name: name, UpdatedAt: time.Now()}
	for _, m := range mons {
		p.Monitors = append(p.Monitors, specFromMonitor(m, nameToFP))
	}
	return p
}

// Pair binds a saved spec to the currently connected monitor that will
// receive its settings.
type Pair struct {
	Spec    MonitorSpec
	Monitor HyprMonitor
}

type MatchResult struct {
	Profile *Profile
	Pairs   []Pair
	Missing []MonitorSpec // in profile but not connected
	Extra   []HyprMonitor // connected but not in profile
}

// matchProfile pairs profile monitors with connected monitors by
// fingerprint. Identical monitors (same fingerprint) are paired in
// port-name order for determinism.
func matchProfile(p *Profile, mons []HyprMonitor) MatchResult {
	res := MatchResult{Profile: p}

	byFP := map[string][]HyprMonitor{}
	for _, m := range mons {
		byFP[m.Fingerprint()] = append(byFP[m.Fingerprint()], m)
	}
	for fp := range byFP {
		sort.Slice(byFP[fp], func(i, j int) bool { return byFP[fp][i].Name < byFP[fp][j].Name })
	}

	for _, spec := range p.Monitors {
		avail := byFP[spec.Fingerprint]
		if len(avail) == 0 {
			res.Missing = append(res.Missing, spec)
			continue
		}
		res.Pairs = append(res.Pairs, Pair{Spec: spec, Monitor: avail[0]})
		byFP[spec.Fingerprint] = avail[1:]
	}
	for _, remaining := range byFP {
		res.Extra = append(res.Extra, remaining...)
	}
	return res
}

// betterThan ranks match results: most monitors matched, then fewest
// missing, then fewest extra, then profile name for stability.
func (a MatchResult) betterThan(b MatchResult) bool {
	if len(a.Pairs) != len(b.Pairs) {
		return len(a.Pairs) > len(b.Pairs)
	}
	if len(a.Missing) != len(b.Missing) {
		return len(a.Missing) < len(b.Missing)
	}
	if len(a.Extra) != len(b.Extra) {
		return len(a.Extra) < len(b.Extra)
	}
	return a.Profile.Name < b.Profile.Name
}

func (a MatchResult) sameScore(b MatchResult) bool {
	return len(a.Pairs) == len(b.Pairs) &&
		len(a.Missing) == len(b.Missing) &&
		len(a.Extra) == len(b.Extra)
}

// bestMatch returns the highest-ranked profile for the connected monitors,
// plus the names of any profiles that tied with it.
func bestMatch(s *Store, mons []HyprMonitor) (best *MatchResult, ties []string, err error) {
	if len(s.Profiles) == 0 {
		return nil, nil, fmt.Errorf("no profiles saved yet; run `monitorprofile save <name>` first")
	}
	var results []MatchResult
	for _, p := range s.Profiles {
		results = append(results, matchProfile(p, mons))
	}
	sort.Slice(results, func(i, j int) bool { return results[i].betterThan(results[j]) })

	if len(results[0].Pairs) == 0 {
		return nil, nil, fmt.Errorf("no profile matches any connected monitor")
	}
	for _, r := range results[1:] {
		if r.sameScore(results[0]) {
			ties = append(ties, r.Profile.Name)
		}
	}
	return &results[0], ties, nil
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// matchFPToName maps each matched fingerprint to the port name it landed
// on in this match.
func matchFPToName(m *MatchResult) map[string]string {
	fpToName := map[string]string{}
	for _, p := range m.Pairs {
		if _, ok := fpToName[p.Spec.Fingerprint]; !ok {
			fpToName[p.Spec.Fingerprint] = p.Monitor.Name
		}
	}
	return fpToName
}

// buildMonConfigs turns a match into the monitor configs to apply, mapping
// each saved spec onto the port name it currently occupies.
func buildMonConfigs(m *MatchResult) []monConfig {
	fpToName := matchFPToName(m)
	var cfgs []monConfig
	for _, p := range m.Pairs {
		cfgs = append(cfgs, monConfigFromSpec(p.Monitor.Name, p.Spec, fpToName))
	}
	return cfgs
}

// workspaceMoves returns the workspace relocations for the profile's
// assignments, skipping any whose target monitor is not connected in this
// match.
func workspaceMoves(m *MatchResult) []WorkspaceMove {
	if m.Profile == nil || len(m.Profile.Workspaces) == 0 {
		return nil
	}
	fpToName := matchFPToName(m)
	var moves []WorkspaceMove
	for _, ws := range m.Profile.Workspaces {
		name, ok := fpToName[ws.Fingerprint]
		if !ok {
			continue // target monitor not plugged in; leave workspace alone
		}
		moves = append(moves, WorkspaceMove{Workspace: ws.Workspace, Monitor: name})
	}
	return moves
}

func applyMatch(m *MatchResult, dryRun bool) error {
	if err := applyMonitors(buildMonConfigs(m), dryRun); err != nil {
		return err
	}
	return applyWorkspaceMoves(workspaceMoves(m), dryRun)
}

func joinBatch(cmds []string) string {
	out := ""
	for i, c := range cmds {
		if i > 0 {
			out += ";"
		}
		out += c
	}
	return out
}
