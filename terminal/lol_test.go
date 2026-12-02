package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func lolKeyMsg(k string) tea.KeyMsg {
	switch k {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "ctrl+s":
		return tea.KeyMsg{Type: tea.KeyCtrlS}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
}

func TestLol(t *testing.T) {
	m := findModel(t, 120, 34)
	dir := t.TempDir()
	path := filepath.Join(dir, "listsoflists.md")
	text := "# Lists\n\n## Goal A\n\n- [ ] a1\n  - [/] a2\n\n## Goal B\n\n- [x] b1\n- [ ] b2\n"
	os.WriteFile(path, []byte(text), 0o644)
	os.WriteFile(lolRegistry(), []byte(path+"\n"+path+"\n/gone/listsoflists.md\n"), 0o644)

	press := func(keys ...string) {
		for _, k := range keys {
			mm, _ := m.key(lolKeyMsg(k))
			m = mm.(model)
		}
	}
	mm, _ := m.command("lol")
	m = mm.(model)
	if m.view != vLol || len(m.lol.lists) != 2 || m.lol.lists[1].title != "Goal B" {
		t.Fatalf("lists: %+v", m.lol.lists)
	}
	if v := m.View(); !strings.Contains(v, "Goal A") || !strings.Contains(v, "1/2") {
		t.Errorf("overview:\n%s", v)
	}

	// Goal B: cycle b2 twice ([ ] → [/] → [x]), save
	press("l", "k", "l", "k", "k")
	if b, _ := os.ReadFile(path); string(b) != text {
		t.Fatal("saved before enter")
	}
	press("enter")
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "- [x] b2\n") || !strings.Contains(string(b), "- [ ] a1") {
		t.Fatalf("after save:\n%s", b)
	}

	// an agent changes the file: the next save refuses
	press("k")
	os.WriteFile(path, []byte(text+"- [ ] new\n"), 0o644)
	press("enter")
	if b, _ := os.ReadFile(path); !strings.HasSuffix(string(b), "- [ ] new\n") || !m.statusErr {
		t.Fatalf("overwrote a changed file:\n%s", b)
	}
	press("esc", "esc") // unsaved: the first esc warns, the second drops
	if m.lol.open != -1 || m.view != vLol {
		t.Fatalf("esc: open %d view %d", m.lol.open, m.view)
	}

	// p prints the selected list to ~/Downloads (macOS cupsfilter)
	home := t.TempDir()
	t.Setenv("HOME", home)
	os.Mkdir(filepath.Join(home, "Downloads"), 0o755)
	press("p")
	if b, err := os.ReadFile(filepath.Join(home, "Downloads", "lol-goal-b.pdf")); err != nil || !strings.HasPrefix(string(b), "%PDF") {
		t.Errorf("pdf: %v (%s)", err, m.status)
	}

	// o edits the file; typing then esc saves it
	press("o", "Z")
	if !m.lol.editing {
		t.Fatal("o did not open the editor")
	}
	press("esc")
	if b, _ := os.ReadFile(path); m.lol.editing || !strings.Contains(string(b), "\nZ## Goal B\n") {
		t.Fatalf("edit not saved:\n%s", b)
	}

	got := lolPrintText("Goal", strings.Split("## Goal\n\n### Part\n- [ ] **one** in `a.go`\n      goes on\n  - [/] two\n\t- [X] three\ntext", "\n"))
	if want := "Goal\n\n[ ] one in a.go goes on\n    [/] two\n    [x] three"; got != want {
		t.Errorf("print text:\n%q\nwant\n%q", got, want)
	}
	if lolCycle("  * [X] done") != "  * [ ] done" || lolCycle("plain") != "plain" {
		t.Error("lolCycle")
	}
}
