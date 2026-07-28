package main

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chzyer/readline"
)

const wizardHelp = `Commands (monitors are referenced by number or port name):
  show                              redraw the layout map
  identify                          flash each monitor's number on screen
  place <m> left-of|right-of|above|below <m2>
                                    snap a monitor next to another
  move <m> <x> <y>                  set exact position (logical pixels)
  swap <m1> <m2>                    swap two monitors' positions
  rotate <m> 0|90|180|270           set rotation
  scale <m> <factor>                set scale (e.g. 1, 1.25, 2)
  mode <m> <WxH@Hz>                 set resolution/refresh (see modes <m>)
  modes <m>                         list available modes
  vrr <m> on|off                    variable refresh rate
  enable <m> / disable <m>          turn a monitor on or off
  mirror <m> <m2> / unmirror <m>    mirror m onto m2's image, or stop
  workspace <n[-n]> <m>             pin workspace(s) to a monitor on apply
  workspace <n[-n]> off             remove a workspace pin
  revert                            restore the layout from wizard start
  save                              save the profile and exit
  quit                              exit (asks about reverting if changed)
  help                              show this help

Every change is applied to the live monitors immediately, so just look up.`

// wizard drives the interactive init/edit loop. All mutations are applied
// live via hyprctl, then w.mons is re-read so the draft always reflects
// reality and `save` snapshots exactly what you see.
type wizard struct {
	name    string
	initial *Profile // layout at wizard start, for revert
	keep    []MonitorSpec
	ws      []WorkspaceSpec // workspace->monitor assignments for this profile
	mons    []HyprMonitor
	in      lineReader
	dirty   bool
}

func cmdInit(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: monitorprofile init <name>")
	}
	return runWizard(args[0], nil)
}

func cmdEdit(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: monitorprofile edit <name>")
	}
	store, err := loadStore()
	if err != nil {
		return err
	}
	p, ok := store.Profiles[args[0]]
	if !ok {
		return fmt.Errorf("no profile named %q (use `init` to create one)", args[0])
	}
	return runWizard(args[0], p)
}

func runWizard(name string, seed *Profile) error {
	mons, err := getMonitors()
	if err != nil {
		return err
	}
	in, err := newLineReader(mons)
	if err != nil {
		return err
	}
	defer in.Close()
	w := &wizard{
		name:    name,
		initial: snapshotProfile("(initial)", mons),
		in:      in,
	}

	if seed != nil {
		m := matchProfile(seed, mons)
		if len(m.Pairs) == 0 {
			return fmt.Errorf("profile %q matches none of the connected monitors; edit it where those monitors are plugged in", name)
		}
		fmt.Printf("applying profile %q to start from (%d/%d monitors here)\n",
			name, len(m.Pairs), len(seed.Monitors))
		if err := applyMatch(&m, false); err != nil {
			return err
		}
		// Monitors in the profile but not connected are preserved on save.
		w.keep = m.Missing
		w.ws = append([]WorkspaceSpec(nil), seed.Workspaces...)
		w.dirty = true
	}
	if err := w.refresh(); err != nil {
		return err
	}

	fmt.Printf("\n=== monitorprofile wizard: %q ===\n", name)
	fmt.Println(wizardHelp)
	w.show()

	for {
		fmt.Println()
		line, err := w.in.ReadLine("monitorprofile> ")
		if err == io.EOF {
			fmt.Println("(input closed; live layout kept, profile NOT saved)")
			return nil
		}
		if err == readline.ErrInterrupt {
			fmt.Println("(^C — type quit to exit)")
			continue
		}
		if err != nil {
			return err
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		done, err := w.dispatch(fields)
		if err != nil {
			fmt.Println("  !", err)
		}
		if done {
			return nil
		}
	}
}

func (w *wizard) dispatch(f []string) (done bool, err error) {
	switch f[0] {
	case "show":
		w.show()
	case "identify":
		err = w.identify()
	case "place":
		err = w.place(f[1:])
	case "move":
		err = w.move(f[1:])
	case "swap":
		err = w.swap(f[1:])
	case "rotate":
		err = w.rotate(f[1:])
	case "scale":
		err = w.setScale(f[1:])
	case "mode":
		err = w.setMode(f[1:])
	case "modes":
		err = w.listModes(f[1:])
	case "vrr":
		err = w.setVRR(f[1:])
	case "enable":
		err = w.setEnabled(f[1:], true)
	case "disable":
		err = w.setEnabled(f[1:], false)
	case "mirror":
		err = w.mirror(f[1:])
	case "unmirror":
		err = w.unmirror(f[1:])
	case "workspace", "ws":
		err = w.setWorkspace(f[1:])
	case "revert":
		err = w.revert()
	case "save":
		if err = w.save(); err == nil {
			return true, nil
		}
	case "quit", "exit":
		return true, w.quit()
	case "help":
		fmt.Println(wizardHelp)
	default:
		err = fmt.Errorf("unknown command %q (try help)", f[0])
	}
	return false, err
}

func (w *wizard) refresh() error {
	mons, err := getMonitors()
	if err != nil {
		return err
	}
	sort.Slice(mons, func(i, j int) bool { return mons[i].ID < mons[j].ID })
	w.mons = mons
	return nil
}

// resolve finds a monitor by wizard number (1-based) or port name.
func (w *wizard) resolve(token string) (HyprMonitor, error) {
	if n, err := strconv.Atoi(token); err == nil {
		if n < 1 || n > len(w.mons) {
			return HyprMonitor{}, fmt.Errorf("no monitor number %d (1-%d)", n, len(w.mons))
		}
		return w.mons[n-1], nil
	}
	for _, m := range w.mons {
		if strings.EqualFold(m.Name, token) {
			return m, nil
		}
	}
	return HyprMonitor{}, fmt.Errorf("no monitor %q", token)
}

func (w *wizard) spec(m HyprMonitor) MonitorSpec {
	return specFromMonitor(m, nameToFPMap(w.mons))
}

// applySpec pushes one monitor's spec live, then re-reads state and
// redraws the map.
func (w *wizard) applySpec(m HyprMonitor, spec MonitorSpec) error {
	return w.applyKeywords(keywordFor(Pair{Spec: spec, Monitor: m}, fpToNameMap(w.mons)))
}

func (w *wizard) applyKeywords(kws ...string) error {
	var batch []string
	for _, kw := range kws {
		batch = append(batch, "keyword "+kw)
	}
	if _, err := hyprctl("--batch", joinBatch(batch)); err != nil {
		return err
	}
	w.dirty = true
	// Hyprland may take a moment to settle mode changes.
	time.Sleep(300 * time.Millisecond)
	if err := w.refresh(); err != nil {
		return err
	}
	w.show()
	return nil
}

func fpToNameMap(mons []HyprMonitor) map[string]string {
	out := map[string]string{}
	for _, m := range mons {
		if _, ok := out[m.Fingerprint()]; !ok {
			out[m.Fingerprint()] = m.Name
		}
	}
	return out
}

// logicalSize is the size a monitor occupies in layout coordinates:
// mode size divided by scale, with width/height swapped when rotated 90/270.
func logicalSize(m HyprMonitor) (int, int) {
	wpx, hpx := m.Width, m.Height
	if m.Transform%2 == 1 {
		wpx, hpx = hpx, wpx
	}
	return int(math.Round(float64(wpx) / m.Scale)), int(math.Round(float64(hpx) / m.Scale))
}

// placeAt computes the position for m placed relative to anchor.
func placeAt(dir string, m, anchor HyprMonitor) (int, int, error) {
	mw, mh := logicalSize(m)
	aw, ah := logicalSize(anchor)
	switch dir {
	case "left-of":
		return anchor.X - mw, anchor.Y, nil
	case "right-of":
		return anchor.X + aw, anchor.Y, nil
	case "above":
		return anchor.X, anchor.Y - mh, nil
	case "below":
		return anchor.X, anchor.Y + ah, nil
	}
	return 0, 0, fmt.Errorf("direction must be left-of, right-of, above or below")
}

func (w *wizard) place(args []string) error {
	if len(args) != 3 {
		return fmt.Errorf("usage: place <m> left-of|right-of|above|below <m2>")
	}
	m, err := w.resolve(args[0])
	if err != nil {
		return err
	}
	anchor, err := w.resolve(args[2])
	if err != nil {
		return err
	}
	if m.Name == anchor.Name {
		return fmt.Errorf("cannot place a monitor relative to itself")
	}
	x, y, err := placeAt(args[1], m, anchor)
	if err != nil {
		return err
	}
	spec := w.spec(m)
	spec.X, spec.Y = x, y
	return w.applySpec(m, spec)
}

func (w *wizard) move(args []string) error {
	if len(args) != 3 {
		return fmt.Errorf("usage: move <m> <x> <y>")
	}
	m, err := w.resolve(args[0])
	if err != nil {
		return err
	}
	x, err1 := strconv.Atoi(args[1])
	y, err2 := strconv.Atoi(args[2])
	if err1 != nil || err2 != nil {
		return fmt.Errorf("x and y must be integers")
	}
	spec := w.spec(m)
	spec.X, spec.Y = x, y
	return w.applySpec(m, spec)
}

func (w *wizard) swap(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: swap <m1> <m2>")
	}
	a, err := w.resolve(args[0])
	if err != nil {
		return err
	}
	b, err := w.resolve(args[1])
	if err != nil {
		return err
	}
	if a.Name == b.Name {
		return fmt.Errorf("cannot swap a monitor with itself")
	}
	sa, sb := w.spec(a), w.spec(b)
	sa.X, sa.Y, sb.X, sb.Y = sb.X, sb.Y, sa.X, sa.Y
	fp := fpToNameMap(w.mons)
	return w.applyKeywords(keywordFor(Pair{Spec: sa, Monitor: a}, fp), keywordFor(Pair{Spec: sb, Monitor: b}, fp))
}

func (w *wizard) rotate(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: rotate <m> 0|90|180|270")
	}
	m, err := w.resolve(args[0])
	if err != nil {
		return err
	}
	transforms := map[string]int{"0": 0, "90": 1, "180": 2, "270": 3}
	t, ok := transforms[args[1]]
	if !ok {
		return fmt.Errorf("rotation must be 0, 90, 180 or 270")
	}
	spec := w.spec(m)
	spec.Transform = t
	return w.applySpec(m, spec)
}

func (w *wizard) setScale(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: scale <m> <factor>")
	}
	m, err := w.resolve(args[0])
	if err != nil {
		return err
	}
	s, err := strconv.ParseFloat(args[1], 64)
	if err != nil || s <= 0 {
		return fmt.Errorf("scale must be a positive number")
	}
	spec := w.spec(m)
	spec.Scale = s
	return w.applySpec(m, spec)
}

func (w *wizard) setMode(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: mode <m> <WxH@Hz>  (see: modes <m>)")
	}
	m, err := w.resolve(args[0])
	if err != nil {
		return err
	}
	// Let Hyprland parse the mode string; snap position/scale/transform on.
	kw := fmt.Sprintf("monitor %s,%s,%dx%d,%s,transform,%d",
		m.Name, args[1], m.X, m.Y, formatFloat(m.Scale), m.Transform)
	return w.applyKeywords(kw)
}

func (w *wizard) listModes(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: modes <m>")
	}
	m, err := w.resolve(args[0])
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, mode := range m.Modes {
		if !seen[mode] {
			seen[mode] = true
			fmt.Println(" ", mode)
		}
	}
	return nil
}

func (w *wizard) setVRR(args []string) error {
	if len(args) != 2 || (args[1] != "on" && args[1] != "off") {
		return fmt.Errorf("usage: vrr <m> on|off")
	}
	m, err := w.resolve(args[0])
	if err != nil {
		return err
	}
	spec := w.spec(m)
	spec.VRR = args[1] == "on"
	return w.applySpec(m, spec)
}

func (w *wizard) setEnabled(args []string, enable bool) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: enable|disable <m>")
	}
	m, err := w.resolve(args[0])
	if err != nil {
		return err
	}
	if !enable {
		return w.applyKeywords(fmt.Sprintf("monitor %s,disable", m.Name))
	}
	// Re-enable at preferred mode to the right of everything; then place it.
	fmt.Println("  enabling at preferred mode; use `place` to position it")
	return w.applyKeywords(fmt.Sprintf("monitor %s,preferred,auto,1", m.Name))
}

func (w *wizard) mirror(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: mirror <m> <m2>")
	}
	m, err := w.resolve(args[0])
	if err != nil {
		return err
	}
	target, err := w.resolve(args[1])
	if err != nil {
		return err
	}
	if m.Name == target.Name {
		return fmt.Errorf("cannot mirror a monitor onto itself")
	}
	spec := w.spec(m)
	spec.MirrorOf = target.Fingerprint()
	return w.applySpec(m, spec)
}

func (w *wizard) unmirror(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: unmirror <m>")
	}
	m, err := w.resolve(args[0])
	if err != nil {
		return err
	}
	spec := w.spec(m)
	spec.MirrorOf = ""
	return w.applySpec(m, spec)
}

// parseWorkspaces expands "2" to ["2"] and "1-4" to ["1","2","3","4"].
func parseWorkspaces(tok string) ([]string, error) {
	lo, hi, ok := strings.Cut(tok, "-")
	if !ok {
		if _, err := strconv.Atoi(tok); err != nil {
			return nil, fmt.Errorf("workspace must be a number or range (e.g. 2 or 1-4)")
		}
		return []string{tok}, nil
	}
	a, err1 := strconv.Atoi(lo)
	b, err2 := strconv.Atoi(hi)
	if err1 != nil || err2 != nil || a < 1 || b < a {
		return nil, fmt.Errorf("bad workspace range %q (want low-high, e.g. 1-4)", tok)
	}
	var out []string
	for n := a; n <= b; n++ {
		out = append(out, strconv.Itoa(n))
	}
	return out, nil
}

// setWorkspace assigns workspace(s) to a monitor (or removes the pin with
// "off"), records it in the profile, and applies it live so it is visible
// immediately.
func (w *wizard) setWorkspace(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: workspace <n[-n]> <monitor>|off")
	}
	spaces, err := parseWorkspaces(args[0])
	if err != nil {
		return err
	}
	if args[1] == "off" {
		for _, ws := range spaces {
			w.removeWorkspace(ws)
		}
		w.dirty = true
		fmt.Printf("  removed pin for workspace(s) %s\n", strings.Join(spaces, ","))
		w.show()
		return nil
	}
	m, err := w.resolve(args[1])
	if err != nil {
		return err
	}
	var dispatch []string
	for _, ws := range spaces {
		w.removeWorkspace(ws)
		w.ws = append(w.ws, WorkspaceSpec{
			Workspace:   ws,
			Fingerprint: m.Fingerprint(),
			Description: m.Description,
		})
		dispatch = append(dispatch, "dispatch moveworkspacetomonitor "+ws+" "+m.Name)
	}
	w.dirty = true
	// Best-effort: workspaces that do not exist yet cannot be moved.
	if _, err := hyprctl("--batch", joinBatch(dispatch)); err != nil {
		return err
	}
	if err := w.refresh(); err != nil {
		return err
	}
	w.show()
	return nil
}

func (w *wizard) removeWorkspace(ws string) {
	out := w.ws[:0]
	for _, s := range w.ws {
		if s.Workspace != ws {
			out = append(out, s)
		}
	}
	w.ws = out
}

// identify flashes each monitor's number on its screen, one at a time.
// Hyprland renders every active notification on the currently focused
// monitor, so overlapping notifications would all collapse onto one
// screen; instead each notification expires before focus moves on.
func (w *wizard) identify() error {
	var focused string
	for _, m := range w.mons {
		if m.Focused {
			focused = m.Name
		}
	}
	fmt.Println("  flashing each monitor in turn...")
	for i, m := range w.mons {
		if m.Disabled {
			continue
		}
		if _, err := hyprctl("dispatch", "focusmonitor", m.Name); err != nil {
			return err
		}
		msg := fmt.Sprintf("fontsize:35   [%d]  %s  (%s)", i+1, m.Description, m.Name)
		if _, err := hyprctl("notify", "-1", "1300", "0", msg); err != nil {
			return err
		}
		time.Sleep(1500 * time.Millisecond)
	}
	if focused != "" {
		_, _ = hyprctl("dispatch", "focusmonitor", focused)
	}
	return nil
}

func (w *wizard) revert() error {
	m := matchProfile(w.initial, w.mons)
	if err := applyMatch(&m, false); err != nil {
		return err
	}
	w.dirty = false
	time.Sleep(300 * time.Millisecond)
	if err := w.refresh(); err != nil {
		return err
	}
	fmt.Println("reverted to the layout from wizard start")
	w.show()
	return nil
}

func (w *wizard) save() error {
	store, err := loadStore()
	if err != nil {
		return err
	}
	p := snapshotProfile(w.name, w.mons)
	// Keep monitors from the edited profile that aren't connected here.
	p.Monitors = append(p.Monitors, w.keep...)
	p.Workspaces = w.ws
	store.Profiles[w.name] = p
	if err := store.save(); err != nil {
		return err
	}
	fmt.Printf("saved profile %q with %d monitor(s)", w.name, len(p.Monitors))
	if len(w.keep) > 0 {
		fmt.Printf(" (%d preserved from the old profile, not connected here)", len(w.keep))
	}
	if len(p.Workspaces) > 0 {
		fmt.Printf(", %d workspace pin(s)", len(p.Workspaces))
	}
	fmt.Println()
	return nil
}

func (w *wizard) quit() error {
	if !w.dirty {
		return nil
	}
	ans, err := w.in.ReadLine("layout was changed but not saved; keep it live or revert? [k/r] ")
	if err == nil && strings.HasPrefix(strings.ToLower(strings.TrimSpace(ans)), "r") {
		return w.revert()
	}
	fmt.Println("keeping current live layout (profile not saved)")
	return nil
}

func (w *wizard) show() {
	fmt.Println()
	fmt.Print(drawMap(w.mons))
	fmt.Println()
	for i, m := range w.mons {
		fmt.Printf("  [%d] %s\n", i+1, describeMonitor(m))
	}
	if len(w.ws) > 0 {
		fmt.Println("  workspace pins (applied on profile apply):")
		for _, s := range sortedWorkspaces(w.ws) {
			connected := ""
			if _, ok := fpToNameMap(w.mons)[s.Fingerprint]; !ok {
				connected = "  (monitor not connected here)"
			}
			fmt.Printf("    ws %-3s -> %s%s\n", s.Workspace, s.Description, connected)
		}
	}
}

// sortedWorkspaces returns the specs ordered by numeric workspace when
// possible, for stable display.
func sortedWorkspaces(ws []WorkspaceSpec) []WorkspaceSpec {
	out := append([]WorkspaceSpec(nil), ws...)
	sort.Slice(out, func(i, j int) bool {
		a, ea := strconv.Atoi(out[i].Workspace)
		b, eb := strconv.Atoi(out[j].Workspace)
		if ea == nil && eb == nil {
			return a < b
		}
		return out[i].Workspace < out[j].Workspace
	})
	return out
}

// drawMap renders enabled monitors as boxes on a character grid,
// preserving relative position and size.
func drawMap(mons []HyprMonitor) string {
	type rect struct {
		x, y, w, h int
		label      string
	}
	var rects []rect
	minX, minY := math.MaxInt, math.MaxInt
	maxX, maxY := math.MinInt, math.MinInt
	for i, m := range mons {
		if m.Disabled {
			continue
		}
		lw, lh := logicalSize(m)
		rects = append(rects, rect{m.X, m.Y, lw, lh, fmt.Sprintf("%d:%s", i+1, m.Name)})
		minX, minY = min(minX, m.X), min(minY, m.Y)
		maxX, maxY = max(maxX, m.X+lw), max(maxY, m.Y+lh)
	}
	if len(rects) == 0 {
		return "  (no enabled monitors)\n"
	}
	// Terminal cells are ~2x taller than wide, so y is divided twice as hard.
	xdiv := max(1, (maxX-minX+69)/70)
	ydiv := max(1, xdiv*2, (maxY-minY+29)/30)
	cols := (maxX-minX)/xdiv + 1
	rows := (maxY-minY)/ydiv + 1
	grid := make([][]rune, rows)
	for r := range grid {
		grid[r] = make([]rune, cols)
		for c := range grid[r] {
			grid[r][c] = ' '
		}
	}
	for _, rc := range rects {
		c0, r0 := (rc.x-minX)/xdiv, (rc.y-minY)/ydiv
		c1, r1 := (rc.x+rc.w-minX)/xdiv-1, (rc.y+rc.h-minY)/ydiv-1
		c1, r1 = max(c1, c0+1), max(r1, r0+1)
		for c := c0; c <= c1; c++ {
			grid[r0][c], grid[r1][c] = '-', '-'
		}
		for r := r0; r <= r1; r++ {
			grid[r][c0], grid[r][c1] = '|', '|'
		}
		grid[r0][c0], grid[r0][c1] = '+', '+'
		grid[r1][c0], grid[r1][c1] = '+', '+'
		for i, ch := range rc.label {
			if c0+2+i >= c1 {
				break
			}
			grid[r0+1][c0+2+i] = ch
		}
	}
	var b strings.Builder
	for _, row := range grid {
		b.WriteString("  ")
		b.WriteString(strings.TrimRight(string(row), " "))
		b.WriteByte('\n')
	}
	return b.String()
}
