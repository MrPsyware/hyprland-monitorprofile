package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/chzyer/readline"
)

// lineReader abstracts wizard input: a readline editor (history, cursor
// keys, tab completion) on a terminal, plain scanning when piped.
type lineReader interface {
	ReadLine(prompt string) (string, error)
	Close() error
}

func newLineReader(mons []HyprMonitor) (lineReader, error) {
	if fi, err := os.Stdin.Stat(); err == nil && fi.Mode()&os.ModeCharDevice == 0 {
		return &scannerReader{s: bufio.NewScanner(os.Stdin)}, nil
	}
	histFile := ""
	if cache, err := os.UserCacheDir(); err == nil {
		dir := filepath.Join(cache, "monitorprofile")
		if err := os.MkdirAll(dir, 0o755); err == nil {
			histFile = filepath.Join(dir, "wizard_history")
		}
	}
	rl, err := readline.NewEx(&readline.Config{
		HistoryFile:     histFile,
		AutoComplete:    wizardCompleter(mons),
		InterruptPrompt: "^C",
	})
	if err != nil {
		return nil, err
	}
	return &readlineReader{rl: rl}, nil
}

type scannerReader struct{ s *bufio.Scanner }

func (r *scannerReader) ReadLine(prompt string) (string, error) {
	fmt.Print(prompt)
	if !r.s.Scan() {
		if err := r.s.Err(); err != nil {
			return "", err
		}
		return "", io.EOF
	}
	return r.s.Text(), nil
}

func (r *scannerReader) Close() error { return nil }

type readlineReader struct{ rl *readline.Instance }

func (r *readlineReader) ReadLine(prompt string) (string, error) {
	r.rl.SetPrompt(prompt)
	return r.rl.Readline()
}

func (r *readlineReader) Close() error { return r.rl.Close() }

// wizardCompleter tab-completes commands, monitor numbers/names, and
// enum arguments.
func wizardCompleter(mons []HyprMonitor) readline.AutoCompleter {
	monItems := func(next ...readline.PrefixCompleterInterface) []readline.PrefixCompleterInterface {
		var items []readline.PrefixCompleterInterface
		for i, m := range mons {
			items = append(items,
				readline.PcItem(strconv.Itoa(i+1), next...),
				readline.PcItem(m.Name, next...))
		}
		return items
	}
	dirs := func() []readline.PrefixCompleterInterface {
		var items []readline.PrefixCompleterInterface
		for _, d := range []string{"left-of", "right-of", "above", "below"} {
			items = append(items, readline.PcItem(d, monItems()...))
		}
		return items
	}
	onOff := []readline.PrefixCompleterInterface{readline.PcItem("on"), readline.PcItem("off")}
	rotations := []readline.PrefixCompleterInterface{
		readline.PcItem("0"), readline.PcItem("90"), readline.PcItem("180"), readline.PcItem("270"),
	}
	return readline.NewPrefixCompleter(
		readline.PcItem("show"),
		readline.PcItem("identify"),
		readline.PcItem("place", monItems(dirs()...)...),
		readline.PcItem("move", monItems()...),
		readline.PcItem("swap", monItems(monItems()...)...),
		readline.PcItem("rotate", monItems(rotations...)...),
		readline.PcItem("scale", monItems()...),
		readline.PcItem("mode", monItems()...),
		readline.PcItem("modes", monItems()...),
		readline.PcItem("vrr", monItems(onOff...)...),
		readline.PcItem("enable", monItems()...),
		readline.PcItem("disable", monItems()...),
		readline.PcItem("mirror", monItems(monItems()...)...),
		readline.PcItem("unmirror", monItems()...),
		readline.PcItem("workspace", monItems(append(monItems(), readline.PcItem("off"))...)...),
		readline.PcItem("ws", monItems(append(monItems(), readline.PcItem("off"))...)...),
		readline.PcItem("revert"),
		readline.PcItem("save"),
		readline.PcItem("quit"),
		readline.PcItem("help"),
	)
}
