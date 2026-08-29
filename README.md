# monitorprofile

Fingerprint-based monitor layouts for Hyprland.

Hyprland port names (`DP-6`, `DP-7`, ...) are assigned in plug order, so they
change when you unplug/replug a dock or move between desks. This tool
identifies each monitor by its **make + model + serial** instead, saves your
layout as a named profile, and re-applies it to whatever port names the
monitors come back on. When a different set of monitors is connected (e.g. a
different office), the best-matching profile is chosen automatically —
partial matches work too, so a profile still applies if only some of its
monitors are plugged in.

## Build & install

```sh
go build -o monitorprofile .
install -m755 monitorprofile ~/.local/bin/
```

## Usage

```text
monitorprofile init <name>          Interactive wizard: arrange live, then save
monitorprofile edit <name>          Wizard again, starting from a saved profile
monitorprofile save <name>          Save the current layout as a profile
monitorprofile apply [name] [-n]    Apply a profile (best match if no name)
monitorprofile status               Show connected monitors and best match
monitorprofile list                 List saved profiles
monitorprofile show <name>          Show a profile's monitors
monitorprofile delete <name>        Delete a profile
monitorprofile watch                Daemon: auto-apply on plug/unplug/reload
```

At a new location, run the wizard:

```sh
monitorprofile init london
```

It draws an ASCII map of the current arrangement and drops you into a
prompt with shell-style line editing: arrow keys for history and cursor
movement, and Tab completion for commands, monitor numbers/names, and
argument values (history persists in `~/.cache/monitorprofile/`). Every
change is applied to the live monitors immediately, so you see the
result as you go:

```text
identify                  flash each monitor's number on its screen
place 2 left-of 3         snap monitor 2 to the left of monitor 3
swap 2 3                  swap two monitors' positions
rotate 4 270              rotate 90/180/270 (0 to reset)
move 1 1920 0             exact position, scale 2 1.25, mode 3 1920x1080@60
disable 1 / enable 1      turn panels off/on, mirror 2 3 / unmirror 2
workspace 1-4 3           pin workspaces 1..4 to monitor 3 (workspace 2 off)
revert                    put everything back the way it was
save                      write the profile and exit
```

`monitorprofile edit <name>` runs the same wizard but first applies the
saved profile, so you can tweak an existing layout. Monitors in the
profile that aren't currently connected are preserved on save.

Quick alternative: arrange monitors by any other means (`hyprctl keyword
monitor ...`, a GUI, ...) and snapshot with `monitorprofile save <name>`.
From then on `monitorprofile apply` (or the watch daemon) picks the right
profile based on what's plugged in.

Profiles are stored in `~/.config/monitorprofile/profiles.json`. Saved
settings per monitor: mode, position, scale, transform, VRR,
mirroring, and disabled state.

## Workspace pinning

A profile can pin workspaces to a particular monitor — e.g. keep
workspaces 1–4 on your main display rather than the laptop panel. Set it
in the wizard (`workspace 1-4 <monitor>`, or `workspace 2 off` to remove
a pin); pins are keyed by the monitor's fingerprint, so they follow the
monitor across port renames just like the layout does.

Pinning is a **one-shot move applied when the profile is applied**, using
`moveworkspacetomonitor` — not a persistent Hyprland `workspace = ...`
binding. So after the profile is applied you can freely drag a workspace
to another monitor (say, move your terminal's workspace elsewhere) and it
stays there; nothing pulls it back during normal use. The pins are
re-asserted only on the next apply — i.e. a manual `apply`, or a hotplug
event when the watch daemon re-applies (a config reload also re-applies,
which re-asserts the pins). Workspaces whose target monitor isn't
connected are left untouched.

## Auto-apply on hotplug

Run the daemon from your Hyprland config. On the classic config format:

```ini
exec-once = monitorprofile watch
```

On the Lua config format (Hyprland 0.56+, e.g. current Omarchy), add to
`autostart.lua` instead:

```lua
o.launch_on_start("monitorprofile watch")   -- Omarchy helper
-- or, without the helper:
hl.on("hyprland.start", function() hl.exec_cmd("monitorprofile watch") end)
```

It listens on Hyprland's event socket and re-applies the best-matching
profile (debounced 2s) whenever a monitor is added or removed, and also
after `configreloaded` — important because a config reload reverts runtime
monitor changes. Keep your generic monitor rule as the only one (e.g.
`monitor = , preferred, auto, 1` / `hl.monitor({ output = "", mode =
"preferred", position = "auto", scale = "auto" })`) and let profiles do the
specific placement; hard-coded per-output rules would fight the daemon and
break on renames anyway.

## Hyprland compatibility

Works on both Hyprland config parsers. On 0.56+ (the Lua parser) the layout
is applied through `hyprctl eval` (`hl.monitor{...}`,
`hl.dispatch(hl.dsp.workspace.move{...})`); on older Hyprland it uses the
legacy `hyprctl keyword` / `dispatch`. The parser is detected automatically.

Omarchy 0.56+ ships its own monitor daemon, `hyprmoncfgd`, which manages the
layout too and will fight this tool. To let monitorprofile own the layout,
disable it: `systemctl --user disable --now hyprmoncfgd.service` (reversible
with `enable --now`).

## Matching rules

- Each saved monitor is matched to a connected monitor with the same
  fingerprint (`make|model|serial`; falls back to the EDID description if
  all three are empty). Duplicate identical monitors are paired in port
  order.
- Profiles are ranked by: most monitors matched, then fewest missing, then
  fewest extra. A tie between two profiles is reported instead of guessing —
  apply one by name.
- Connected monitors not in the chosen profile are left untouched.
