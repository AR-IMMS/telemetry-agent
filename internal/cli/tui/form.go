package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

var readClipboard = clipboardText

type formField struct {
	label          string
	placeholder    string
	defaultValue   string
	initialValue   string
	required       bool
	masked         bool
	isToggle       bool
	defaultChecked bool
}

type formModel struct {
	title       string
	subtitle    string
	submitLabel string
	fields      []formField
	inputs      [][]rune
	cursors     []int
	checked     []bool
	focus       int // 0..len(fields)-1 = fields, len(fields) = Submit button
	width       int
	errMsg      string
	completed   bool
	cancelled   bool
}

func newFormModel(title, submitLabel string, fields []formField) formModel {
	inputs := make([][]rune, len(fields))
	cursors := make([]int, len(fields))
	checked := make([]bool, len(fields))
	for i, f := range fields {
		if f.isToggle {
			checked[i] = f.defaultChecked
		} else if f.initialValue != "" {
			inputs[i] = []rune(f.initialValue)
			cursors[i] = len(inputs[i])
		}
	}
	return formModel{
		title:       title,
		submitLabel: submitLabel,
		fields:      fields,
		inputs:      inputs,
		cursors:     cursors,
		checked:     checked,
		width:       defaultCardWidth,
	}
}

func (m *formModel) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = clampWidth(msg.Width - 2)
		}
	case tea.KeyMsg:
		if msg.Type == tea.KeyCtrlV && m.focus < len(m.fields) {
			if m.fields[m.focus].isToggle {
				return nil
			}
			text, err := readClipboard()
			if err != nil {
				m.errMsg = err.Error()
				return nil
			}
			m.insertRunes(m.focus, []rune(text))
			m.errMsg = ""
			return nil
		}
		switch msg.Type {
		case tea.KeyCtrlC, tea.KeyEsc:
			m.cancelled = true
			return tea.Quit
		case tea.KeyUp, tea.KeyShiftTab:
			if m.focus > 0 {
				m.focus--
				m.errMsg = ""
			}
			return nil
		case tea.KeyDown, tea.KeyTab:
			if m.focus < len(m.fields) {
				m.focus++
				m.errMsg = ""
			}
			return nil
		case tea.KeyEnter:
			if m.focus < len(m.fields) {
				m.focus++
				m.errMsg = ""
				return nil
			}
			return m.validateAndSubmit()
		}
		if m.focus >= len(m.fields) {
			return nil
		}
		if m.fields[m.focus].isToggle {
			m.handleToggleKey(msg)
			return nil
		}
		m.handleEditKey(msg)
	}
	return nil
}

func (m *formModel) validateAndSubmit() tea.Cmd {
	var missing []string
	firstMissing := -1
	for i, f := range m.fields {
		if !f.isToggle && f.required && strings.TrimSpace(string(m.inputs[i])) == "" {
			missing = append(missing, f.label)
			if firstMissing < 0 {
				firstMissing = i
			}
		}
	}
	if len(missing) > 0 {
		m.errMsg = "Required: " + strings.Join(missing, ", ")
		m.focus = firstMissing
		return nil
	}
	m.errMsg = ""
	m.completed = true
	return tea.Quit
}

func (m *formModel) handleToggleKey(msg tea.KeyMsg) {
	idx := m.focus
	switch msg.Type {
	case tea.KeySpace, tea.KeyLeft, tea.KeyRight:
		m.checked[idx] = !m.checked[idx]
		m.errMsg = ""
	case tea.KeyRunes:
		if len(msg.Runes) == 1 && (msg.Runes[0] == 'x' || msg.Runes[0] == 'X') {
			m.checked[idx] = !m.checked[idx]
			m.errMsg = ""
		}
	}
}

func (m *formModel) handleEditKey(msg tea.KeyMsg) {
	idx := m.focus
	switch msg.Type {
	case tea.KeyLeft:
		if m.cursors[idx] > 0 {
			m.cursors[idx]--
		}
	case tea.KeyRight:
		if m.cursors[idx] < len(m.inputs[idx]) {
			m.cursors[idx]++
		}
	case tea.KeyHome, tea.KeyCtrlA:
		m.cursors[idx] = 0
	case tea.KeyEnd, tea.KeyCtrlE:
		m.cursors[idx] = len(m.inputs[idx])
	case tea.KeyCtrlU:
		m.inputs[idx] = nil
		m.cursors[idx] = 0
	case tea.KeyBackspace:
		pos := m.cursors[idx]
		if pos > 0 {
			buf := m.inputs[idx]
			m.inputs[idx] = append(buf[:pos-1], buf[pos:]...)
			m.cursors[idx] = pos - 1
		}
	case tea.KeyDelete:
		pos := m.cursors[idx]
		if pos < len(m.inputs[idx]) {
			buf := m.inputs[idx]
			m.inputs[idx] = append(buf[:pos], buf[pos+1:]...)
		}
	case tea.KeySpace:
		m.insertRunes(idx, []rune{' '})
	case tea.KeyRunes:
		m.insertRunes(idx, msg.Runes)
	}
}

func (m *formModel) insertRunes(idx int, runes []rune) {
	cleaned := make([]rune, 0, len(runes))
	for _, r := range runes {
		if r < ' ' || r == 127 {
			continue
		}
		cleaned = append(cleaned, r)
	}
	if len(cleaned) == 0 {
		return
	}
	pos := m.cursors[idx]
	buf := m.inputs[idx]
	next := make([]rune, 0, len(buf)+len(cleaned))
	next = append(next, buf[:pos]...)
	next = append(next, cleaned...)
	next = append(next, buf[pos:]...)
	m.inputs[idx] = next
	m.cursors[idx] = pos + len(cleaned)
}

func (m formModel) value(idx int) string {
	val := strings.TrimSpace(string(m.inputs[idx]))
	if val == "" {
		return m.fields[idx].defaultValue
	}
	return val
}

func (m formModel) boolValue(idx int) bool {
	if idx < 0 || idx >= len(m.checked) {
		return false
	}
	return m.checked[idx]
}

func (m formModel) view() string {
	labelWidth := 0
	hasToggle := false
	for _, f := range m.fields {
		if f.isToggle {
			hasToggle = true
		}
		w := len(f.label)
		if f.required {
			w += 2 // " *"
		}
		if w > labelWidth {
			labelWidth = w
		}
	}

	var b strings.Builder
	b.WriteString(styleHeader.Render(" " + m.title + " "))
	b.WriteString("\n")
	if m.subtitle != "" {
		b.WriteString(styleHint.Render(m.subtitle))
		b.WriteString("\n")
	}
	b.WriteString("\n")

	for i, f := range m.fields {
		prefix := "  "
		if i == m.focus {
			prefix = styleOK.Render("› ")
		}

		labelText := f.label
		padLen := labelWidth - len(f.label)
		var renderedLabel string
		if f.required {
			padLen -= 2
			if i == m.focus {
				renderedLabel = styleValue.Render(labelText) + " " + styleErr.Render("*")
			} else {
				renderedLabel = styleDim.Render(labelText) + " " + styleErr.Render("*")
			}
		} else if i == m.focus {
			renderedLabel = styleValue.Render(labelText)
		} else {
			renderedLabel = styleDim.Render(labelText)
		}
		if padLen > 0 {
			renderedLabel += strings.Repeat(" ", padLen)
		}

		raw := m.inputs[i]
		placeholder := f.placeholder
		if placeholder == "" && f.defaultValue != "" {
			placeholder = "default: " + f.defaultValue
		}

		var display string
		if f.isToggle {
			box := styleDim.Render("[ ]")
			if m.checked[i] {
				box = styleOK.Render("[x]")
			}
			if f.placeholder != "" {
				display = box + " " + styleHint.Render(f.placeholder)
			} else {
				display = box
			}
		} else if i == m.focus {
			shown := raw
			if f.masked {
				shown = []rune(strings.Repeat("*", len(raw)))
			}
			pos := m.cursors[i]
			if pos > len(shown) {
				pos = len(shown)
			}
			if len(shown) == 0 {
				display = styleOK.Render("▌") + styleHint.Render(placeholder)
			} else {
				display = string(shown[:pos]) + styleOK.Render("▌") + string(shown[pos:])
			}
		} else if len(raw) > 0 {
			if f.masked {
				display = styleDim.Render(strings.Repeat("*", len(raw)))
			} else {
				display = styleValue.Render(string(raw))
			}
		} else if f.defaultValue != "" {
			display = styleDim.Render(f.defaultValue)
		} else {
			display = styleDim.Render("-")
		}

		b.WriteString(fmt.Sprintf("%s%s  %s\n", prefix, renderedLabel, display))
	}

	b.WriteString("\n")
	if m.focus == len(m.fields) {
		b.WriteString("  " + styleOK.Render("› ") + styleBadgeOK.Render(" "+m.submitLabel+" ") + "\n")
	} else {
		b.WriteString("    " + styleDim.Render("[ "+m.submitLabel+" ]") + "\n")
	}

	if m.errMsg != "" {
		b.WriteString("\n" + styleBadgeErr.Render(" "+m.errMsg+" ") + "\n")
	}

	toggleHint := ""
	if hasToggle {
		toggleHint = "  •  space: toggle"
	}
	b.WriteString("\n" + styleErr.Render("*") + styleHint.Render(" required  •  ↑/↓: move  •  enter: next/submit"+toggleHint+"  •  ←/→/ctrl+u: edit  •  esc: cancel"))
	return styleCard.MaxWidth(clampWidth(m.width)).Render(b.String()) + "\n"
}

func parseHostTagsCSV(raw string) map[string]string {
	tags := map[string]string{}
	for _, entry := range strings.Split(raw, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(entry), "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if ok && k != "" && v != "" {
			tags[k] = v
		}
	}
	return tags
}
