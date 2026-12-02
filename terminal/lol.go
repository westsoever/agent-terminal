package main

// LOL: the lists of lists that the /lol skill wrote. The skill adds each listsoflists.md it writes to ~/.agent/lol.txt
// (one absolute path per line); every `## goal` in those files is one list here. k opens a list, k on an item cycles
// its box ([ ] → [/] → [x]), enter saves the boxes to the file, esc goes back (twice when there are unsaved boxes).
// p prints the selected list to ~/Downloads/lol-<title>.pdf.
// o edits the whole file in the terminal: ctrl+s saves, esc saves and closes. A save first checks that the file
// on disk is still what was read, so an agent's edit in between is never overwritten.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
)

const vLol view = 1003

var lolBoxRe = regexp.MustCompile(`^(\s*[-*] \[)([ /xX])(\] .*)$`)

type lolList struct {
	path, title string
	start, end  int // its lines in the file: [start, end)
}

type lolState struct {
	lists   []lolList
	open    int      // the list whose items are shown; -1 on the overview
	listSel int      // the overview's selection, kept while a list is open
	orig    string   // the open file as read
	lines   []string // the open file, with the boxes cycled so far
	dirty   bool
	discard bool // esc once with unsaved boxes: esc again drops them
	editing bool
	ta      textarea.Model
}

func lolRegistry() string { return filepath.Join(agentHome(), "lol.txt") }

// lolSections: every "## " section of a file as one list; a file without any is one list named after its folder.
func lolSections(path, text string) []lolList {
	lines := strings.Split(text, "\n")
	var out []lolList
	for i, l := range lines {
		if strings.HasPrefix(l, "## ") {
			if n := len(out); n > 0 {
				out[n-1].end = i
			}
			out = append(out, lolList{path: path, title: strings.TrimSpace(l[3:]), start: i, end: len(lines)})
		}
	}
	if len(out) == 0 {
		out = append(out, lolList{path: path, title: filepath.Base(filepath.Dir(path)), end: len(lines)})
	}
	return out
}

// loadLol reads the registry; paths that are gone or listed twice are skipped.
func loadLol() []lolList {
	b, _ := os.ReadFile(lolRegistry())
	seen := map[string]bool{}
	var out []lolList
	for _, p := range strings.Split(string(b), "\n") {
		if p = strings.TrimSpace(p); p == "" || seen[p] {
			continue
		}
		seen[p] = true
		if t, err := os.ReadFile(p); err == nil {
			out = append(out, lolSections(p, string(t))...)
		}
	}
	return out
}

// lolItems: the line numbers of the boxes in lines[start:end].
func lolItems(lines []string, start, end int) []int {
	var out []int
	for i := start; i < end && i < len(lines); i++ {
		if lolBoxRe.MatchString(lines[i]) {
			out = append(out, i)
		}
	}
	return out
}

// lolCycle: [ ] → [/] → [x] → [ ].
func lolCycle(l string) string {
	m := lolBoxRe.FindStringSubmatch(l)
	if m == nil {
		return l
	}
	next := map[string]string{" ": "/", "/": "x", "x": " ", "X": " "}[m[2]]
	return m[1] + next + m[3]
}

func (m *model) lolCommand() {
	m.view, m.zoom, m.listSel = vLol, false, 0
	m.lol = lolState{lists: loadLol(), open: -1}
}

func (m *model) lolOpenList(i int) {
	l := m.lol.lists[i]
	b, err := os.ReadFile(l.path)
	if err != nil {
		m.setErr(err.Error())
		return
	}
	m.lol.listSel, m.lol.open, m.listSel = i, i, 0
	m.lol.orig = string(b)
	m.lol.lines = strings.Split(m.lol.orig, "\n")
	m.lol.dirty, m.lol.discard = false, false
	// the sections may have moved since the overview was read
	for _, s := range lolSections(l.path, m.lol.orig) {
		if s.title == l.title {
			m.lol.lists[i] = s
		}
	}
}

// lolWrite writes text to path when the file still holds orig; otherwise it says so and writes nothing.
func lolWrite(path, orig, text string) error {
	cur, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if string(cur) != orig {
		return errChanged
	}
	return os.WriteFile(path, []byte(text), 0o644)
}

type lolErr string

func (e lolErr) Error() string { return string(e) }

const errChanged = lolErr("the file changed on disk since it was opened; nothing saved, open it again")

func (m *model) lolSave() {
	l := m.lol.lists[m.lol.open]
	text := strings.Join(m.lol.lines, "\n")
	if err := lolWrite(l.path, m.lol.orig, text); err != nil {
		m.setErr(err.Error())
		return
	}
	m.lol.orig, m.lol.dirty, m.lol.discard = text, false, false
	m.setStatus("saved " + tildify(l.path))
}

// lolItemText: the box line i and the lines that continue it (indented deeper, not a box, a heading or empty),
// joined into one text without the box.
func lolItemText(lines []string, i int) string {
	mm := lolBoxRe.FindStringSubmatch(strings.ReplaceAll(lines[i], "\t", "  "))
	if mm == nil {
		return ""
	}
	lead := len(mm[1]) - len(strings.TrimLeft(mm[1], " "))
	parts := []string{strings.TrimSpace(mm[3][2:])}
	for _, l := range lines[i+1:] {
		l = strings.ReplaceAll(l, "\t", "  ")
		if t := strings.TrimLeft(l, " "); t == "" || len(l)-len(t) <= lead || lolBoxRe.MatchString(l) {
			break
		}
		parts = append(parts, strings.TrimSpace(l))
	}
	return unMd(mdPlain(strings.Join(parts, " ")))
}

// lolPrintText: the list as the terminal shows it, for paper: the title, then only the boxes, each subtask indented
// one step (4 spaces) per level, long items wrapped under their text; no "- ", headings or markdown marks.
func lolPrintText(title string, lines []string) string {
	const width = 80
	out := []string{title, ""}
	for i, l := range lines {
		mm := lolBoxRe.FindStringSubmatch(strings.ReplaceAll(l, "\t", "  "))
		if mm == nil {
			continue
		}
		pad := strings.Repeat("    ", (len(mm[1])-len(strings.TrimLeft(mm[1], " ")))/2)
		box := "[" + strings.ToLower(mm[2]) + "] "
		for j, w := range wrap(lolItemText(lines, i), max(20, width-len(pad)-len(box))) {
			if j == 0 {
				out = append(out, pad+box+w)
			} else {
				out = append(out, pad+"    "+w)
			}
		}
	}
	return strings.Join(out, "\n")
}

var lolSlugRe = regexp.MustCompile(`[^a-zA-Z0-9]+`)

// lolPDF prints one list to ~/Downloads/<title>.pdf with macOS's own cupsfilter (plain text, monospace).
func lolPDF(title, text string) (string, error) {
	f, err := os.CreateTemp("", "lol-*.txt")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	f.WriteString(text + "\n")
	f.Close()
	pdf, err := exec.Command("cupsfilter", "-i", "text/plain", "-m", "application/pdf", f.Name()).Output()
	if err != nil || len(pdf) == 0 {
		return "", fmt.Errorf("cupsfilter failed: %v", err)
	}
	name := strings.Trim(lolSlugRe.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if name == "" {
		name = "list"
	}
	out := filepath.Join(os.Getenv("HOME"), "Downloads", "lol-"+name+".pdf")
	return out, os.WriteFile(out, pdf, 0o644)
}

// lolKey: the LOL view's keys in key mode. done=false lets the key fall through (the command line, help, wall).
func (m *model) lolKey(k tea.KeyMsg) (bool, tea.Cmd) {
	ks, K := k.String(), m.cfg.Keys
	if ks == K.Command || ks == "?" || ks == K.Wall {
		return false, nil
	}
	n := len(m.lol.lists)
	var items []int
	if m.lol.open >= 0 {
		l := m.lol.lists[m.lol.open]
		items = lolItems(m.lol.lines, l.start, l.end)
		n = len(items)
	}
	if ks != "esc" {
		m.lol.discard = false
	}
	switch {
	case ks == K.Next || ks == "down":
		if m.listSel < n-1 {
			m.listSel++
		}
	case ks == K.Prev || ks == "up":
		if m.listSel > 0 {
			m.listSel--
		}
	case ks == K.Refresh && m.lol.open < 0:
		m.lolCommand()
	case ks == K.Reply && m.lol.open < 0 && m.listSel < len(m.lol.lists):
		m.lolOpenList(m.listSel)
	case ks == K.Reply && m.lol.open >= 0 && m.listSel < len(items):
		i := items[m.listSel]
		m.lol.lines[i] = lolCycle(m.lol.lines[i])
		m.lol.dirty = true
	case ks == "enter" && m.lol.open >= 0 && m.lol.dirty:
		m.lolSave()
	case ks == K.Open && n > 0:
		i := m.lol.open
		if i < 0 {
			i = m.listSel
		}
		return true, m.lolEdit(i)
	case ks == "p" && len(m.lol.lists) > 0:
		i, lines := m.lol.open, m.lol.lines
		if i < 0 {
			i = m.listSel
			b, _ := os.ReadFile(m.lol.lists[i].path)
			lines = strings.Split(string(b), "\n")
		}
		l := m.lol.lists[i]
		if out, err := lolPDF(l.title, lolPrintText(l.title, lines[min(l.start, len(lines)):min(l.end, len(lines))])); err != nil {
			m.setErr("pdf: " + err.Error())
		} else {
			m.setStatus("saved " + tildify(out))
		}
	case ks == "esc" && m.lol.open >= 0:
		if m.lol.dirty && !m.lol.discard {
			m.lol.discard = true
			m.setErr("unsaved boxes: enter saves them, esc again drops them")
			return true, nil
		}
		m.listSel, m.lol.open, m.lol.dirty, m.lol.discard = m.lol.listSel, -1, false, false
		m.status = ""
		m.lol.lists = loadLol()
	case ks == "esc":
		m.view, m.status = vDesk, ""
	}
	return true, nil
}

// lolEdit opens the whole file of list i in the in-terminal editor, the cursor on that list's heading.
func (m *model) lolEdit(i int) tea.Cmd {
	l := m.lol.lists[i]
	b, err := os.ReadFile(l.path)
	if err != nil {
		m.setErr(err.Error())
		return nil
	}
	ta := textarea.New()
	ta.ShowLineNumbers = false
	ta.CharLimit, ta.MaxHeight = 0, 0
	ta.Prompt = ""
	ta.SetWidth(m.w - 6)
	ta.SetHeight(max(3, m.h-8))
	ta.SetValue(string(b))
	for ta.Line() > 0 { // SetValue leaves the cursor at the end
		ta.CursorUp()
	}
	for n := 0; ta.Line() < l.start && n < 100000; n++ { // CursorDown moves by screen rows; a long line takes several
		ta.CursorDown()
	}
	ta.CursorStart()
	m.lol.ta, m.lol.editing, m.lol.listSel = ta, true, i
	m.lol.orig = string(b)
	if m.lol.open >= 0 { // the editor replaces the open list's unsaved boxes
		m.lol.open, m.lol.dirty, m.listSel = -1, false, i
	}
	m.setStatus("editing " + tildify(l.path) + "   ctrl+s save · esc save and close")
	return m.lol.ta.Focus()
}

func (m model) lolEditKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	path := m.lol.lists[m.lol.listSel].path
	switch ks := k.String(); ks {
	case "ctrl+s", "esc":
		if text := m.lol.ta.Value(); text != m.lol.orig && !(ks == "esc" && m.lol.discard) {
			if err := lolWrite(path, m.lol.orig, text); err != nil {
				m.setErr(err.Error() + " (esc again closes without saving)")
				m.lol.discard = true
				return m, nil
			}
			m.lol.orig = text
			m.setStatus("saved " + tildify(path))
		} else if ks == "esc" {
			m.status = ""
		}
		m.lol.discard = false
		if ks == "esc" {
			m.lol.editing = false
			m.lol.ta.Blur()
			m.lol.lists = loadLol()
			m.listSel = min(m.listSel, max(0, len(m.lol.lists)-1))
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.lol.ta, cmd = m.lol.ta.Update(k)
	return m, cmd
}

func (m model) lolView(h int) []string {
	if m.lol.editing {
		ta := m.lol.ta
		ta.SetWidth(m.w - 6)
		ta.SetHeight(h - 2)
		var body []string
		for _, l := range strings.Split(ta.View(), "\n") {
			body = append(body, " "+l)
		}
		title := []seg{s("LOL ", cWhite), s(tildify(m.lol.lists[m.lol.listSel].path), cGrey), s("   ctrl+s save · esc save and close", cDark)}
		return indent(box(m.w-2, h, title, cDark, body))
	}
	var rows [][]seg
	if m.lol.open < 0 {
		for _, l := range m.lol.lists {
			b, _ := os.ReadFile(l.path)
			lines := strings.Split(string(b), "\n")
			done, all := 0, lolItems(lines, l.start, l.end)
			for _, i := range all {
				if strings.Contains(lines[i], "[x]") || strings.Contains(lines[i], "[X]") {
					done++
				}
			}
			rows = append(rows, []seg{s(padTo(l.title, m.w-50), cText), s(padTo(" "+strconv.Itoa(done)+"/"+strconv.Itoa(len(all)), 8), cOrange),
				s(" "+tildify(l.path), cDark)})
		}
		return m.listBox("LISTS OF LISTS   "+m.cfg.Keys.Reply+" open · o edit the file · p pdf to Downloads · R re-read", rows, h,
			"no lists yet: /lol <goal> in a session writes one (registered in "+tildify(lolRegistry())+")")
	}
	l := m.lol.lists[m.lol.open]
	for _, i := range lolItems(m.lol.lines, l.start, l.end) {
		st := cText
		if mm := lolBoxRe.FindStringSubmatch(m.lol.lines[i]); mm != nil && (mm[2] == "x" || mm[2] == "X") {
			st = cDark
		}
		lead := m.lol.lines[i][:len(m.lol.lines[i])-len(strings.TrimLeft(m.lol.lines[i], " \t"))]
		mm := lolBoxRe.FindStringSubmatch(m.lol.lines[i])
		rows = append(rows, []seg{s(lead+"["+mm[2]+"] "+lolItemText(m.lol.lines, i), st)})
	}
	title := strings.ToUpper(l.title) + "   " + m.cfg.Keys.Reply + " cycle [ ] [/] [x] · enter save · o edit · p pdf · esc back"
	if m.lol.dirty {
		title += "   (unsaved)"
	}
	return m.listBox(title, rows, h, "no boxes in this list")
}
