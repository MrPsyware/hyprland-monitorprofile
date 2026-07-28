package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"sort"
	"time"
)

const usage = `monitorprofile - fingerprint-based monitor layouts for Hyprland

Monitors are identified by make/model/serial, so profiles keep working
when port names (DP-6, DP-7, ...) change after an unplug/replug.

Usage:
  monitorprofile init <name>          Interactive wizard: arrange live, then save
  monitorprofile edit <name>          Wizard again, starting from a saved profile
  monitorprofile save <name>          Save the current layout as a profile
  monitorprofile apply [name] [-n]    Apply a profile (best match if no name)
  monitorprofile status               Show connected monitors and best match
  monitorprofile list                 List saved profiles
  monitorprofile show <name>          Show a profile's monitors
  monitorprofile delete <name>        Delete a profile
  monitorprofile watch                Daemon: auto-apply on plug/unplug/reload

Flags for apply:
  -n, --dry-run   Print the hyprctl commands instead of running them
`

func main() {
	log.SetFlags(log.Ltime)
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "init":
		err = cmdInit(args)
	case "edit":
		err = cmdEdit(args)
	case "save":
		err = cmdSave(args)
	case "apply":
		err = cmdApply(args)
	case "status":
		err = cmdStatus()
	case "list":
		err = cmdList()
	case "show":
		err = cmdShow(args)
	case "delete":
		err = cmdDelete(args)
	case "watch":
		err = cmdWatch()
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func cmdSave(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: monitorprofile save <name>")
	}
	name := args[0]
	mons, err := getMonitors()
	if err != nil {
		return err
	}
	store, err := loadStore()
	if err != nil {
		return err
	}
	prev, existed := store.Profiles[name]
	p := snapshotProfile(name, mons)
	// A plain save only re-snapshots the monitor layout; keep any workspace
	// pins already configured for this profile (set via the wizard).
	if existed {
		p.Workspaces = prev.Workspaces
	}
	store.Profiles[name] = p
	if err := store.save(); err != nil {
		return err
	}
	verb := "saved"
	if existed {
		verb = "updated"
	}
	fmt.Printf("%s profile %q with %d monitor(s):\n", verb, name, len(mons))
	for _, m := range mons {
		fmt.Printf("  %s\n", describeMonitor(m))
	}
	if len(p.Workspaces) > 0 {
		fmt.Printf("  (kept %d workspace pin(s))\n", len(p.Workspaces))
	}
	return nil
}

func cmdApply(args []string) error {
	fs := flag.NewFlagSet("apply", flag.ExitOnError)
	dryRun := fs.Bool("dry-run", false, "print commands instead of running them")
	fs.BoolVar(dryRun, "n", *dryRun, "shorthand for --dry-run")
	if err := fs.Parse(args); err != nil {
		return err
	}
	mons, err := getMonitors()
	if err != nil {
		return err
	}
	store, err := loadStore()
	if err != nil {
		return err
	}

	var match *MatchResult
	if fs.NArg() > 0 {
		p, ok := store.Profiles[fs.Arg(0)]
		if !ok {
			return fmt.Errorf("no profile named %q", fs.Arg(0))
		}
		m := matchProfile(p, mons)
		if len(m.Pairs) == 0 {
			return fmt.Errorf("profile %q matches none of the connected monitors", p.Name)
		}
		match = &m
	} else {
		var ties []string
		match, ties, err = bestMatch(store, mons)
		if err != nil {
			return err
		}
		if len(ties) > 0 {
			return fmt.Errorf("ambiguous match: %q ties with %v; apply one by name", match.Profile.Name, ties)
		}
	}

	reportMatch(match)
	if err := applyMatch(match, *dryRun); err != nil {
		return err
	}
	if !*dryRun {
		fmt.Printf("applied profile %q\n", match.Profile.Name)
	}
	return nil
}

func cmdStatus() error {
	mons, err := getMonitors()
	if err != nil {
		return err
	}
	fmt.Println("Connected monitors:")
	for _, m := range mons {
		fmt.Printf("  %s\n", describeMonitor(m))
	}
	store, err := loadStore()
	if err != nil {
		return err
	}
	match, ties, err := bestMatch(store, mons)
	if err != nil {
		fmt.Println("\nBest match: none -", err)
		return nil
	}
	fmt.Printf("\nBest match: %q (%d/%d monitors matched, %d unmatched connected)\n",
		match.Profile.Name, len(match.Pairs), len(match.Profile.Monitors), len(match.Extra))
	if len(ties) > 0 {
		fmt.Printf("  ties with: %v\n", ties)
	}
	return nil
}

func cmdList() error {
	store, err := loadStore()
	if err != nil {
		return err
	}
	if len(store.Profiles) == 0 {
		fmt.Println("no profiles saved")
		return nil
	}
	names := make([]string, 0, len(store.Profiles))
	for name := range store.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p := store.Profiles[name]
		fmt.Printf("%-20s %d monitor(s), updated %s\n", name, len(p.Monitors), p.UpdatedAt.Format("2006-01-02 15:04"))
	}
	return nil
}

func cmdShow(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: monitorprofile show <name>")
	}
	store, err := loadStore()
	if err != nil {
		return err
	}
	p, ok := store.Profiles[args[0]]
	if !ok {
		return fmt.Errorf("no profile named %q", args[0])
	}
	fmt.Printf("profile %q (updated %s)\n", p.Name, p.UpdatedAt.Format("2006-01-02 15:04"))
	for _, s := range p.Monitors {
		state := fmt.Sprintf("%dx%d@%s at %d,%d scale %s transform %d",
			s.Width, s.Height, formatFloat(s.RefreshRate), s.X, s.Y, formatFloat(s.Scale), s.Transform)
		if s.Disabled {
			state = "disabled"
		} else if s.MirrorOf != "" {
			state += " mirror of " + s.MirrorOf
		}
		fmt.Printf("  %-40s %s\n", s.Description, state)
	}
	for _, s := range sortedWorkspaces(p.Workspaces) {
		fmt.Printf("  workspace %-3s -> %s\n", s.Workspace, s.Description)
	}
	return nil
}

func cmdDelete(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: monitorprofile delete <name>")
	}
	store, err := loadStore()
	if err != nil {
		return err
	}
	if _, ok := store.Profiles[args[0]]; !ok {
		return fmt.Errorf("no profile named %q", args[0])
	}
	delete(store.Profiles, args[0])
	if err := store.save(); err != nil {
		return err
	}
	fmt.Printf("deleted profile %q\n", args[0])
	return nil
}

const debounce = 2 * time.Second

// cmdWatch listens on Hyprland's event socket and re-applies the best
// matching profile whenever monitors are added/removed or the config is
// reloaded (a reload reverts runtime `keyword` changes).
func cmdWatch() error {
	autoApply() // bring the layout in line at startup

	events := make(chan string, 16)
	go func() {
		var timer <-chan time.Time
		for {
			select {
			case ev := <-events:
				switch ev {
				case "monitoradded", "monitorremoved", "configreloaded":
					log.Printf("event %s, applying in %s", ev, debounce)
					timer = time.After(debounce)
				}
			case <-timer:
				timer = nil
				autoApply()
			}
		}
	}()

	for {
		conn, err := eventSocket()
		if err != nil {
			return err
		}
		log.Print("watching Hyprland events")
		err = readEvents(conn, events)
		conn.Close()
		log.Printf("event socket closed (%v), reconnecting in 3s", err)
		time.Sleep(3 * time.Second)
	}
}

func autoApply() {
	mons, err := getMonitors()
	if err != nil {
		log.Printf("could not read monitors: %v", err)
		return
	}
	store, err := loadStore()
	if err != nil {
		log.Printf("could not load profiles: %v", err)
		return
	}
	match, ties, err := bestMatch(store, mons)
	if err != nil {
		log.Printf("no profile applied: %v", err)
		return
	}
	if len(ties) > 0 {
		log.Printf("ambiguous match (%q ties with %v), not applying", match.Profile.Name, ties)
		return
	}
	if err := applyMatch(match, false); err != nil {
		log.Printf("applying %q failed: %v", match.Profile.Name, err)
		return
	}
	log.Printf("applied profile %q (%d/%d monitors)", match.Profile.Name, len(match.Pairs), len(match.Profile.Monitors))
}

func describeMonitor(m HyprMonitor) string {
	state := fmt.Sprintf("%dx%d@%s at %d,%d scale %s",
		m.Width, m.Height, formatFloat(m.RefreshRate), m.X, m.Y, formatFloat(m.Scale))
	if m.Transform != 0 {
		state += fmt.Sprintf(" transform %d", m.Transform)
	}
	if m.Disabled {
		state = "disabled"
	}
	return fmt.Sprintf("%-8s %-40s %s", m.Name, m.Description, state)
}

func reportMatch(m *MatchResult) {
	for _, p := range m.Pairs {
		fmt.Printf("  %-8s <- %s\n", p.Monitor.Name, p.Spec.Description)
	}
	for _, s := range m.Missing {
		fmt.Printf("  (missing) %s\n", s.Description)
	}
	for _, e := range m.Extra {
		fmt.Printf("  (unmanaged) %s %s\n", e.Name, e.Description)
	}
}
