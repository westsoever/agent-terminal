package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// A reply written to an agent that is gone is not sent to whichever agent is selected now; the box keeps it.
func TestReplyToGoneAgentKeepsBox(t *testing.T) {
	sent := false
	old := transmitFn
	transmitFn = func(Agent, string, []string) string { sent = true; return "ok" }
	t.Cleanup(func() { transmitFn = old })
	m := newModel()
	m.w, m.h = 140, 40
	m.agents = fleet()
	m.selSID = "a"
	m.mode = mTyping
	m.ed.open("gone", "/tmp", 80)
	m.ed.ta.SetValue("approve it")
	mm, cmd := m.typingKey(tea.KeyMsg{Type: tea.KeyEnter})
	m = mm.(model)
	if cmd != nil || sent || m.mode != mTyping || m.ed.ta.Value() != "approve it" || !m.statusErr || !strings.Contains(m.status, "gone") {
		t.Errorf("cmd %v sent %v mode %v value %q status %q", cmd != nil, sent, m.mode, m.ed.ta.Value(), m.status)
	}
}

func fakeKeys(t *testing.T) *[]string {
	var got []string
	old := sendKeysFn
	sendKeysFn = func(_ string, keys ...string) string { got = append(got, keys...); return "ok" }
	t.Cleanup(func() { sendKeysFn = old })
	return &got
}

// Terminal.app: the digit carries the option text, so send.js presses nothing when the screen shows another menu.
func TestSendDigitTerminalCarriesOption(t *testing.T) {
	got := fakeKeys(t)
	if res := sendDigit(Agent{Name: "miso", TTY: "ttys001", InTerminal: true}, 2, "No", Last{}); res != "ok" {
		t.Fatal(res)
	}
	if strings.Join(*got, "|") != "want:2:No|2" {
		t.Errorf("keys %q", *got)
	}
}

// Ghostty: the transcript is read again; the same question sends, one that moved on refuses.
func TestSendDigitGhosttyRereadsTranscript(t *testing.T) {
	seen := Last{Question: "Run it?", Options: []string{"Yes", "No"}, Menu: true}
	oldRead := readLastFn
	t.Cleanup(func() { readLastFn = oldRead })
	a := Agent{Name: "soii", TTY: "ttys002", Ghostty: true, Transcript: "/x.jsonl"}

	got := fakeKeys(t)
	readLastFn = func(string, string) Last { return seen }
	if res := sendDigit(a, 1, "Yes", seen); res != "ok" || strings.Join(*got, "|") != "1" {
		t.Errorf("same menu: res %q keys %q", res, *got)
	}

	got = fakeKeys(t)
	for name, now := range map[string]Last{
		"answered":       {Text: "done"},
		"other question": {Question: "Delete it?", Options: []string{"Yes", "No"}, Menu: true},
		"other option":   {Question: "Run it?", Options: []string{"Always", "No"}, Menu: true},
	} {
		readLastFn = func(string, string) Last { return now }
		if res := sendDigit(a, 1, "Yes", seen); !strings.Contains(res, "soii moved on, look again") || len(*got) != 0 {
			t.Errorf("%s: res %q keys %q", name, res, *got)
		}
	}
}

// A send to Ghostty that went out says it is unconfirmed.
func TestGhosttySentIsUnconfirmed(t *testing.T) {
	m := newModel()
	m.agents = []Agent{{SID: "g", Name: "soii", Ghostty: true}}
	mm, _ := m.Update(sentMsg{"g", "soii", "hello", "ok"})
	if s := mm.(model).status; !strings.Contains(s, "unconfirmed") {
		t.Errorf("status %q", s)
	}
}

// The go-to-window command names the agent it was made for, even when the list changes before it runs.
func TestGotoCopiesName(t *testing.T) {
	old := raiseTabFn
	raiseTabFn = func(string) string { return "ok" }
	t.Cleanup(func() { raiseTabFn = old })
	m := newModel()
	m.agents = fleet()
	m.agents[0].TTY = "ttys001"
	m.selSID = "a"
	_, cmd := m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(m.cfg.Keys.Goto)})
	if cmd == nil {
		t.Fatalf("no command for %q", m.cfg.Keys.Goto)
	}
	m.agents[0].Name = "renamed"
	if msg := cmd().(sentMsg); msg.name != "miso" {
		t.Errorf("name %q", msg.name)
	}
}

// fakeAttach puts a "claude" on PATH that prints out and then waits, as claude attach would.
func fakeAttach(t *testing.T, out string) {
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf '" + out + "'\nexec sleep 30\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

// A background send fails when the attach draws nothing in time, and a menu check refuses a screen without the option.
func TestBgStepsRefuses(t *testing.T) {
	old := bgReadyWait
	bgReadyWait = 300 * time.Millisecond
	t.Cleanup(func() { bgReadyWait = old })

	fakeAttach(t, "")
	if res := bgSteps("job", bgKey("1")); !strings.Contains(res, "drew nothing") {
		t.Errorf("silent attach: %q", res)
	}

	bgReadyWait = 3 * time.Second
	fakeAttach(t, `\\033[1m❯ 1. Yes\\033[0m\\n  2. No\\n`)
	if res := bgSteps("job", bgStep{expect: "Always allow"}, bgKey("1")); !strings.Contains(res, "menu on screen changed") {
		t.Errorf("other menu: %q", res)
	}
	if res := bgSteps("job", bgStep{expect: "No"}, bgKey("2")); res != "ok" {
		t.Errorf("same menu: %q", res)
	}
}

// send.js presses a digit only while the menu at the bottom of the screen shows that option (macOS only).
func TestSendJSMenuShows(t *testing.T) {
	if _, err := exec.LookPath("osascript"); err != nil {
		t.Skip("no osascript")
	}
	p := filepath.Join(t.TempDir(), "s.js")
	// a later run() replaces send.js's own: it calls menuShows with the arguments
	if err := os.WriteFile(p, []byte(string(sendJS)+"\nfunction run(argv) { return String(menuShows(argv[0], argv[1], argv[2])); }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	screen := "Do you want to proceed?\n❯ 1. Yes\n  2. Yes, and don't ask again for this command\n  3. No, and tell Claude what to do differently\n"
	for _, c := range []struct{ n, want, res string }{
		{"1", "Yes", "true"},
		{"3", "No, and tell Claude what to do differently", "true"},
		{"2", "No", "false"},
		{"4", "Yes", "false"},
		{"2", "Yes", "false"}, // another option that only starts the same
	} {
		out, err := exec.Command("osascript", "-l", "JavaScript", p, screen, c.n, c.want).Output()
		if err != nil || strings.TrimSpace(string(out)) != c.res {
			t.Errorf("%s %q: %q %v", c.n, c.want, out, err)
		}
	}
	narrow := "❯ 1. Yes, and don't ask ag…\n  2. No\n"
	for _, c := range []struct{ n, want, res string }{
		{"1", "Yes, and don't ask again for this command", "true"},
		{"1", "Yes", "false"},
	} {
		out, err := exec.Command("osascript", "-l", "JavaScript", p, narrow, c.n, c.want).Output()
		if err != nil || strings.TrimSpace(string(out)) != c.res {
			t.Errorf("%s %q: %q %v", c.n, c.want, out, err)
		}
	}
}
